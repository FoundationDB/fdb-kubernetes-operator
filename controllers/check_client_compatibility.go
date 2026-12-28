/*
 * check_client_compatibility.go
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

package controllers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/go-logr/logr"

	corev1 "k8s.io/api/core/v1"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
)

// minimumRecoveryTimeForClients is how old the last recovery has to be before the clients in the status count as all
// clients. The cluster controller keeps them in memory and each coordinator tells it about its clients every 5 seconds, so
// a new cluster controller starts with an empty list.
const minimumRecoveryTimeForClients = 30 * time.Second

// maximumRepairDelayForClients is how long a process group can have one of the conditionsWithImmediateRepair before the check
// no longer waits for the clients. The wait also holds back the steps that repair the cluster. Without a limit a failure that
// causes one recovery after the other, or that keeps the time since the last recovery out of the status, would hold back its
// own repair.
const maximumRepairDelayForClients = 5 * time.Minute

// conditionsWithImmediateRepair has the conditions that deleteTerminalPods, addServices, addPVCs and addPods repair in the same
// reconciliation. PodFailing is also set for a running Pod with a container that is not ready and for a Pod that hangs in its
// deletion. Only a replacement repairs these, but the wait ends after maximumRepairDelayForClients for them too. All other
// conditions are only repaired by a replacement of the process group.
var conditionsWithImmediateRepair = map[fdbv1beta2.ProcessGroupConditionType]fdbv1beta2.None{
	fdbv1beta2.PodFailing:     {},
	fdbv1beta2.MissingPod:     {},
	fdbv1beta2.MissingPVC:     {},
	fdbv1beta2.MissingService: {},
}

// checkClientCompatibility confirms that all clients are compatible with the
// version of FoundationDB configured on the cluster.
type checkClientCompatibility struct{}

// reconcile runs the reconciler's work.
func (c checkClientCompatibility) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	if !cluster.Status.Configured && !cluster.IsBeingUpgraded() {
		return nil
	}

	if cluster.Spec.IgnoreUpgradabilityChecks {
		return nil
	}

	runningVersion, err := fdbv1beta2.ParseFdbVersion(cluster.Status.RunningVersion)
	if err != nil {
		return &requeue{curError: err}
	}

	version, err := fdbv1beta2.ParseFdbVersion(cluster.Spec.Version)
	if err != nil {
		return &requeue{curError: err}
	}

	if !runningVersion.SupportsVersionChange(version) {
		return &requeue{
			message: fmt.Sprintf(
				"cluster version change from version %s to version %s is not supported",
				runningVersion,
				version,
			),
		}
	}

	if version.IsProtocolCompatible(runningVersion) {
		return nil
	}

	adminClient, err := r.getAdminClient(logger, cluster)
	if err != nil {
		return &requeue{curError: err}
	}
	defer func() {
		_ = adminClient.Close()
	}()

	// If the status is not cached, we have to fetch it.
	if status == nil {
		status, err = getDatabaseStatus(ctx, adminClient)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	ignoredLogGroups := make(map[fdbv1beta2.LogGroup]fdbv1beta2.None)
	for _, logGroup := range cluster.GetIgnoreLogGroupsForUpgrade() {
		ignoredLogGroups[logGroup] = fdbv1beta2.None{}
	}

	unsupportedClients, err := getUnsupportedClients(status, cluster.Spec.Version, ignoredLogGroups)
	if err != nil {
		return &requeue{curError: err}
	}

	if len(unsupportedClients) > 0 {
		message := fmt.Sprintf(
			"%d clients do not support version %s: %s", len(unsupportedClients),
			cluster.Spec.Version, strings.Join(unsupportedClients, ", "),
		)
		r.Recorder.Event(cluster, corev1.EventTypeNormal, "UnsupportedClient", message)
		logger.Info("Deferring reconciliation due to unsupported clients", "message", message)
		return &requeue{message: message, delay: 1 * time.Minute}
	}

	// Without the recovery state, or without a database, the status has 0 seconds and the wait would have no end.
	secondsSinceLastRecovered := status.Cluster.RecoveryState.SecondsSinceLastRecovered
	if cluster.Status.Configured &&
		runningVersion.SupportsRecoveryState() && r.EnableRecoveryState &&
		secondsSinceLastRecovered < minimumRecoveryTimeForClients.Seconds() &&
		!isRepairOverdue(cluster) {
		return &requeue{
			message: fmt.Sprintf(
				"last recovery was %.2f seconds ago, the status may not have all clients yet",
				secondsSinceLastRecovered,
			),
			delay: 10 * time.Second,
		}
	}

	return nil
}

// isRepairOverdue returns true if a process group is marked for removal, has had one of the conditionsWithImmediateRepair for
// longer than maximumRepairDelayForClients, or has had another failure for so long that it can be replaced automatically.
func isRepairOverdue(cluster *fdbv1beta2.FoundationDBCluster) bool {
	maximumDelay := int(maximumRepairDelayForClients.Seconds())
	canReplace := cluster.GetEnableAutomaticReplacements() &&
		cluster.GetMaxConcurrentAutomaticReplacements() > 0
	for _, processGroup := range cluster.Status.ProcessGroups {
		if processGroup.IsMarkedForRemoval() {
			return true
		}

		_, failureTime := processGroup.NeedsReplacementWithConditions(
			maximumDelay,
			maximumDelay,
			conditionsWithImmediateRepair,
		)
		if failureTime == 0 && canReplace {
			_, failureTime = processGroup.NeedsReplacementWithConditions(
				cluster.GetFailureDetectionTimeSeconds(),
				cluster.GetTaintReplacementTimeSeconds(),
				cluster.GetConditionsThatNeedReplacement(),
			)
		}

		if failureTime != 0 {
			return true
		}
	}

	return false
}

// getUnsupportedClients check if all clients supports at least the target version. If a process supports a newer version than
// the target version, then the assumption is that the client also supports the older version, including the target version.
// Other checks could fail because the FDB cluster only maintains a list of samples for the client information, that list
// has an upper limit on how many samples will be tracked. Each list for a specific version has its own limit, so it's
// possible that clients are in different lists.
func getUnsupportedClients(
	status *fdbv1beta2.FoundationDBStatus,
	targetVersion string,
	ignoredLogGroups map[fdbv1beta2.LogGroup]fdbv1beta2.None,
) ([]string, error) {
	var unsupportedClients []string

	processAddresses := map[string]fdbv1beta2.None{}
	for _, process := range status.Cluster.Processes {
		processAddresses[process.Address.MachineAddress()] = fdbv1beta2.None{}
	}

	version, err := fdbv1beta2.ParseFdbVersion(targetVersion)
	if err != nil {
		return nil, err
	}

	for _, versionInfo := range status.Cluster.Clients.SupportedVersions {
		if versionInfo.ProtocolVersion == "Unknown" {
			continue
		}

		clientVersion, err := fdbv1beta2.ParseFdbVersion(versionInfo.ClientVersion)
		if err != nil {
			return nil, err
		}

		// If the version is protocol compatible or newer than the targeted version, then the current client
		// supports the targeted version.
		if clientVersion.IsProtocolCompatible(version) || clientVersion.IsAtLeast(version) {
			continue
		}

		// If we are here, the client has a lower version than the targeted version, so the client doesn't support the
		// targeted version and wouldn't be able to connect to the cluster. The loop collects additional information
		// about the client, like the IP address and the log group to help a human operator to update the incompatible
		// client.
		for _, client := range versionInfo.MaxProtocolClients {
			if _, ok := ignoredLogGroups[client.LogGroup]; ok {
				continue
			}

			addr, err := fdbv1beta2.ParseProcessAddress(client.Address)
			// In case we are not able to parse the address, we assume it is an unsupported client.
			if err != nil {
				unsupportedClients = append(unsupportedClients, client.Description())
				continue
			}

			// If the address is from a running process, it's probably something running in one of the FoundationDB
			// Pods, like someone manually ran `fdbcli`.
			if _, ok := processAddresses[addr.MachineAddress()]; ok {
				continue
			}

			unsupportedClients = append(unsupportedClients, client.Description())
		}
	}

	return unsupportedClients, nil
}
