/*
 * remove.go
 *
 * This source file is part of the FoundationDB open source project
 *
 * Copyright 2018-2026 Apple Inc. and the FoundationDB project authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package removals

import (
	"fmt"
	"math"
	"net"
	"slices"

	"k8s.io/utils/ptr"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbstatus"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient"
	"github.com/go-logr/logr"
)

const (
	// UnknownZone maps all process groups that are not known to the FoundationDB status.
	UnknownZone = "foundationdb.org/unknown"
	// TerminatingZone maps all process groups that have the condition ResourcesTerminating.
	TerminatingZone = "foundationdb.org/terminating"
)

// GetProcessGroupsToRemove returns a list of process groups to be removed based on the removal mode.
func GetProcessGroupsToRemove(
	removalMode fdbv1beta2.PodUpdateMode,
	removals map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus,
) (fdbv1beta2.FaultDomain, []*fdbv1beta2.ProcessGroupStatus, error) {
	if removalMode == fdbv1beta2.PodUpdateModeAll {
		var deletions []*fdbv1beta2.ProcessGroupStatus

		for _, zoneProcesses := range removals {
			deletions = append(deletions, zoneProcesses...)
		}

		return "cluster", deletions, nil
	}

	if removalMode == fdbv1beta2.PodUpdateModeProcessGroup {
		for _, zoneProcesses := range removals {
			if len(zoneProcesses) < 1 {
				continue
			}

			// Fetch the first process group and delete it
			return zoneProcesses[0].FaultDomain, []*fdbv1beta2.ProcessGroupStatus{
				zoneProcesses[0],
			}, nil
		}
	}

	if removalMode == fdbv1beta2.PodUpdateModeZone {
		var pickedZone fdbv1beta2.FaultDomain
		currentMaxZone := math.MinInt

		// Pick the zone with the most processes in.
		for zoneName, zoneProcesses := range removals {
			if zoneName == TerminatingZone {
				continue
			}

			if len(zoneProcesses) > currentMaxZone {
				currentMaxZone = len(zoneProcesses)
				pickedZone = zoneName
			}
		}

		if pickedZone == "" {
			return "", nil, nil
		}

		return pickedZone, removals[pickedZone], nil
	}

	if removalMode == fdbv1beta2.PodUpdateModeNone {
		return "None", nil, nil
	}

	return "", nil, fmt.Errorf("unknown deletion mode: \"%s\"", removalMode)
}

// GetZonedRemovals returns a map with the zone as key and a list of process groups IDs to be removed.
// If the process group has not an associated process in the cluster status the zone will be UnknownZone.
// if the process group has the ResourcesTerminating condition the zone will be TerminatingZone.
func GetZonedRemovals(
	processGroupsToRemove []*fdbv1beta2.ProcessGroupStatus,
) (map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus, int64, error) {
	var latestRemovalTimestamp int64

	zoneMap := map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus{}
	for _, processGroup := range processGroupsToRemove {
		// Using the ResourcesTerminating is not a complete precise measurement of the time when we
		// actually removed the process group, but it should be a good indicator to how long the process group is in
		// that state.
		removalTimestamp := ptr.Deref[int64](
			processGroup.GetConditionTime(fdbv1beta2.ResourcesTerminating),
			0,
		)
		if removalTimestamp > 0 {
			if removalTimestamp > latestRemovalTimestamp {
				latestRemovalTimestamp = removalTimestamp
			}
			zoneMap[TerminatingZone] = append(zoneMap[TerminatingZone], processGroup)
			continue
		}

		zone := processGroup.FaultDomain
		if zone == "" {
			zone = UnknownZone
		}
		zoneMap[zone] = append(zoneMap[zone], processGroup)
	}

	return zoneMap, latestRemovalTimestamp, nil
}

// GetRemainingMap returns a map that indicates if a process group is fully excluded in the cluster.
func GetRemainingMap(
	logger logr.Logger,
	adminClient fdbadminclient.AdminClient,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	minRecoverySeconds float64,
) (map[string]bool, error) {
	remainingMap, addresses, processClasses := getAddressesToValidateBeforeRemoval(
		logger,
		cluster,
		status,
	)
	if len(addresses) == 0 {
		return nil, nil
	}

	// The CanSafelyExcludeProcessesWithRecoveryState will run the exclusion command for processes that are either assumed to be fully excluded
	// and processes that are currently missing from the machine-readable status. If it's not safe to run the exclude command
	// we will block all further checks and assume that those processes are not yet excluded. This should reduce the risk
	// of successive recoveries because of the exclusion call.
	// If only stateless process groups have to be validated, we cap the minimum time since the last recovery. This is
	// done to not block the removal of stateless processes for too long, e.g. when the degraded fault tolerance or a
	// recent recovery is caused by the process that should be removed. Stateless exclusions don't require any data
	// movement, but excluding a process that runs a transaction system role (e.g. a proxy or resolver) can still trigger
	// a recovery, so we don't skip the check completely. The maximum number of active generations enforced by the
	// default safety checks only protects against a cluster that is already struggling to recover, it doesn't limit
	// the recovery frequency of a healthy cluster.
	if fdbv1beta2.AllStateless(slices.Values(processClasses)) {
		minRecoverySeconds = MinimumRecoveryTimeForStatelessExclusion(minRecoverySeconds)
	}

	err := fdbstatus.CanSafelyExcludeProcessesWithRecoveryState(cluster, status, minRecoverySeconds)
	if err != nil {
		return nil, err
	}

	remaining, err := fdbstatus.CanSafelyRemoveFromStatus(logger, adminClient, addresses, status)
	if err != nil {
		return nil, err
	}

	if len(remaining) > 0 {
		logger.Info("Exclusions to complete", "remainingServers", remaining)
	}

	for _, address := range remaining {
		remainingMap[address.String()] = true
	}

	return remainingMap, nil
}

// getAddressesToValidateBeforeRemoval returns the addresses that must be checked before removal. The first return value is
// a map with the addresses and localities to be checked, the value will always be false. The second return value is a
// slice containing all addresses and localities that must be checked.
func getAddressesToValidateBeforeRemoval(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
) (map[string]bool, []fdbv1beta2.ProcessAddress, []fdbv1beta2.ProcessClass) {
	// If status is nil, processGroupIDsInStatus returns nil and every marked-for-removal
	// process group will fail the presence check below — meaning all entries get re-validated
	// via the missingInStatus path in CanSafelyRemoveFromStatus.
	processGroupsInStatus := processGroupIDsInStatus(cluster, status)
	addresses := make([]fdbv1beta2.ProcessAddress, 0, len(cluster.Status.ProcessGroups))
	processClasses := make([]fdbv1beta2.ProcessClass, 0, len(cluster.Status.ProcessGroups))
	for _, processGroup := range cluster.Status.ProcessGroups {
		if !processGroup.IsMarkedForRemoval() {
			continue
		}

		// Trust IsExcluded() only when at least one process of the process group is currently visible in the live status.
		// Otherwise force re-validation via the missingInStatus path in CanSafelyRemoveFromStatus.
		if processGroup.IsExcluded() {
			if _, present := processGroupsInStatus[processGroup.ProcessGroupID]; present {
				continue
			}
			logger.Info(
				"Re-validating exclusion: process group is flagged excluded but missing from machine-readable status",
				"processGroupID",
				processGroup.ProcessGroupID,
			)
		}

		// This process group has to be validated, so its process class is relevant for the safety checks.
		processClasses = append(processClasses, processGroup.ProcessClass)

		// If we use localities for exclusions we don't have to care about the addresses.
		if cluster.UseLocalitiesForExclusion() {
			addresses = append(
				addresses,
				fdbv1beta2.ProcessAddress{StringAddress: processGroup.GetExclusionString()},
			)
			// If the process is not a potential log server it is enough to make use of the locality based exclusions.
			// Otherwise, we have to include the IP address to make sure we detect log servers that are currently not
			// part of the worker list, e.g. because they are partitioned.
			if !processGroup.ProcessClass.IsLogProcess() {
				continue
			}
		}

		if len(processGroup.Addresses) == 0 {
			logger.Info(
				"Getting remaining removals to check for exclusion",
				"processGroupID",
				processGroup.ProcessGroupID,
				"reason",
				"missing address",
			)
			continue
		}

		// Add all addresses to make sure all seen addresses of a process are excluded.
		for _, pAddr := range processGroup.Addresses {
			// Kubernetes can hand out the IP address of a removed Pod to a different Pod. If a process of another
			// process group is currently using this address, it is not possible that the old process is serving any roles on that
			// address anymore. Checking this address would block the removal as the process of the other process
			// group is not excluded, and excluding it would exclude the unrelated process. This is only safe when
			// locality based exclusions are used, as in that case the locality of the process group is still validated
			// above. Without locality based exclusions the address is the only way to validate the exclusion.
			if cluster.UseLocalitiesForExclusion() &&
				ipReusedByOtherProcessGroup(cluster, status, pAddr, processGroup.ProcessGroupID) {
				logger.Info(
					"Ignoring address of process group that is used by a different process group",
					"processGroupID",
					processGroup.ProcessGroupID,
					"address",
					pAddr,
				)
				continue
			}

			addresses = append(addresses, fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP(pAddr)})
		}
	}

	if len(addresses) == 0 {
		return nil, nil, nil
	}

	remainingMap := make(map[string]bool, len(addresses))
	for _, address := range addresses {
		remainingMap[address.String()] = false
	}

	return remainingMap, addresses, processClasses
}

// ipReusedByOtherProcessGroup returns true if the machine-readable status contains a process with the provided IP
// address that belongs to a different process group and no process of the provided process group is reporting with
// this IP address. If a process of the provided process group is still reporting with this address, e.g. because
// multiple processes share the same IP address, the address must still be validated.
func ipReusedByOtherProcessGroup(
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	ip string,
	processGroupID fdbv1beta2.ProcessGroupID,
) bool {
	if status == nil {
		return false
	}

	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return false
	}

	usedByOtherProcessGroup := false
	for _, process := range status.Cluster.Processes {
		if !cluster.ProcessSharesDC(process) || !process.Address.IPAddress.Equal(parsedIP) {
			continue
		}

		instanceID, ok := process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey]
		if !ok {
			continue
		}

		if fdbv1beta2.ProcessGroupID(instanceID) == processGroupID {
			return false
		}

		usedByOtherProcessGroup = true
	}

	return usedByOtherProcessGroup
}

// processGroupIDsInStatus returns the set of process group IDs that have at least one process
// reporting in the machine-readable status for the cluster's DC. Multi-process pods share an
// instance ID across all their processes, so the loop will overwrite the entry for the same
// instance ID multiple times — that is fine because we only care about presence. Note that
// this means the set will NOT catch the case where a single process of a multi-process pod is
// down or not reporting: as long as one process for the group reports, the entry is present.
func processGroupIDsInStatus(
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
) map[fdbv1beta2.ProcessGroupID]fdbv1beta2.None {
	if status == nil {
		return nil
	}
	present := make(map[fdbv1beta2.ProcessGroupID]fdbv1beta2.None)
	for _, process := range status.Cluster.Processes {
		if !cluster.ProcessSharesDC(process) {
			continue
		}
		id, ok := process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey]
		if !ok {
			continue
		}
		present[fdbv1beta2.ProcessGroupID(id)] = fdbv1beta2.None{}
	}
	return present
}

// RemovalAllowed returns if we are allowed to remove the process group or if we have to wait to ensure a safe deletion.
func RemovalAllowed(lastDeletion int64, currentTimestamp int64, waitTime int) (int64, bool) {
	ts := currentTimestamp - int64(waitTime)
	if lastDeletion > ts {
		return lastDeletion - ts, false
	}

	return 0, true
}

// MaxMinimumRecoveryTimeForStatelessExclusion is the upper limit in seconds for the minimum time since the last
// recovery that is required before stateless processes are excluded.
const MaxMinimumRecoveryTimeForStatelessExclusion = 30.0

// MinimumRecoveryTimeForStatelessExclusion returns the minimum time in seconds since the last recovery that is required
// before stateless processes are excluded. The configured value is capped at MaxMinimumRecoveryTimeForStatelessExclusion.
func MinimumRecoveryTimeForStatelessExclusion(configured float64) float64 {
	return min(configured, MaxMinimumRecoveryTimeForStatelessExclusion)
}
