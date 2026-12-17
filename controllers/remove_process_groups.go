/*
 * remove_process_groups.go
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
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/buggify"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/coordination"
	fdberrors "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/errors"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/removals"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbstatus"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	unknownDurationSeconds = -1.0
)

// removeProcessGroups provides a reconciliation step for removing process groups as part of a
// shrink or replacement.
type removeProcessGroups struct{}

// reconcile runs the reconciler's work.
func (u removeProcessGroups) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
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

	remainingMap, err := removals.GetRemainingMap(
		logger,
		adminClient,
		cluster,
		status,
		r.MinimumRecoveryTimeForExclusion,
	)
	if err != nil {
		return &requeue{curError: err, delayedRequeue: true, delay: 10 * time.Second}
	}

	coordinators := fdbstatus.GetCoordinatorsFromStatus(status)
	allExcluded, newExclusions, processGroupsToRemove := r.getProcessGroupsToRemove(
		logger,
		cluster,
		remainingMap,
		coordinators,
	)
	// If no process groups are marked to remove we have to check if all process groups are excluded.
	if len(processGroupsToRemove) == 0 {
		if !allExcluded {
			// Wait longer before the next try, e.g. if the exclude command failed for processes that are missing in
			// the machine-readable status because the cluster is not yet reporting all the required information
			// after an upgrade. FDB recommends to retry the exclude command after 30 seconds in this case.
			return &requeue{
				message: "Reconciliation needs to exclude more processes",
				delay:   30 * time.Second,
			}
		}

		return nil
	}

	// Update the cluster to reflect the new exclusions in our status
	if newExclusions {
		err = r.updateOrApply(ctx, cluster)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	// Ensure we only remove process groups that are not blocked to be removed by the buggify config.
	processGroupsToRemove = buggify.FilterBlockedRemovals(cluster, processGroupsToRemove)
	// If all of the process groups are filtered out we can stop doing the next steps.
	if len(processGroupsToRemove) == 0 {
		return nil
	}

	// We don't use the "cached" of the cluster status from the CRD to minimize the window between data loss (e.g. a node
	// or a set of Pods is not reachable anymore). We still end up with the risk to actually query the FDB cluster and after that
	// query the cluster gets into a degraded state.
	hasDesiredFaultTolerance := fdbstatus.HasDesiredFaultToleranceFromStatus(
		logger,
		status,
		cluster,
	)
	if !hasDesiredFaultTolerance {
		// If the database is not available, we don't remove any process group. The bypass below is only meant for a
		// degraded fault tolerance of the storage, log or coordinator subsystem.
		if !status.Client.DatabaseStatus.Available {
			return &requeue{
				message: "Removals cannot proceed because the cluster is not available",
				delay:   30 * time.Second,
			}
		}

		// Removing a stateless process group cannot reduce the fault tolerance of the storage, log or coordinator
		// subsystem, so those removals must not be blocked by a degraded fault tolerance. Otherwise, the removal can
		// deadlock, e.g. when the degraded fault tolerance is caused by the process that should be removed.
		statelessProcessGroups := getStatelessProcessGroups(processGroupsToRemove)
		if len(statelessProcessGroups) == 0 {
			return &requeue{
				message: "Removals cannot proceed because cluster has degraded fault tolerance",
				delay:   30 * time.Second,
			}
		}

		logger.Info(
			"Cluster has degraded fault tolerance, only removing stateless process groups",
			"stateless", len(statelessProcessGroups),
			"blocked", len(processGroupsToRemove)-len(statelessProcessGroups),
		)
		processGroupsToRemove = statelessProcessGroups
	}

	// In addition to that we should add the same logic as in the exclude step
	// to ensure we never exclude/remove more process groups than desired.
	zonedRemovals, lastDeletion, err := removals.GetZonedRemovals(processGroupsToRemove)
	if err != nil {
		return &requeue{curError: err}
	}

	// If the operator is allowed to delete all process groups at the same time we don't enforce any safety checks.
	if cluster.GetRemovalMode() != fdbv1beta2.PodUpdateModeAll {
		// To ensure we are not deletion zones faster than Kubernetes actually removes Pods we are adding a wait time
		// if we have resources in the terminating state. We will only block if the terminating state was recently (in the
		// last minute).
		waitTime, allowed := removals.RemovalAllowed(
			lastDeletion,
			time.Now().Unix(),
			cluster.GetWaitBetweenRemovalsSeconds(),
		)
		if !allowed {
			return &requeue{
				message: fmt.Sprintf(
					"not allowed to remove process groups, waiting: %vs",
					waitTime,
				),
				delay: time.Duration(waitTime) * time.Second,
			}
		}
	}

	zone, zoneRemovals, err := removals.GetProcessGroupsToRemove(
		cluster.GetRemovalMode(),
		zonedRemovals,
	)
	if err != nil {
		return &requeue{curError: err}
	}

	logger.Info(
		"Removing process groups",
		"zone",
		zone,
		"count",
		len(zoneRemovals),
		"deletionMode",
		cluster.GetRemovalMode(),
	)
	// This will return a map of the newly removed ProcessGroups and the ProcessGroups with the ResourcesTerminating condition
	removedProcessGroups := r.removeProcessGroups(
		ctx,
		logger,
		cluster,
		zoneRemovals,
		zonedRemovals[removals.TerminatingZone],
	)
	err = includeProcessGroup(ctx, logger, r, status, cluster, removedProcessGroups, adminClient)
	if err != nil {
		// If the inclusion is blocked or another issues happened we will retry in 60 seconds.
		return &requeue{curError: err, delayedRequeue: true, delay: 60 * time.Second}
	}

	return nil
}

func removeProcessGroup(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) error {
	podName := processGroup.GetPodName(cluster)
	var deletionError error

	pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, podName)
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}

	if err == nil {
		value, ok := pod.Annotations[fdbv1beta2.IsolateProcessGroupAnnotation]
		if ok {
			// Ignore the parsing error here and assume the pod was not isolated.
			isolated, _ := strconv.ParseBool(value)
			if isolated {
				return fmt.Errorf(
					"not allowed to delete Pod and the assosicated resources as the Pod is isolated",
				)
			}
		}

		if pod.DeletionTimestamp.IsZero() {
			err = r.PodLifecycleManager.DeletePod(ctx, r, pod)
			if err != nil {
				deletionError = fmt.Errorf("could not delete Pod: %w", err)
			}
		}
	}

	// TODO(johscheuer): https://github.com/FoundationDB/fdb-kubernetes-operator/issues/1638
	pvcs := &corev1.PersistentVolumeClaimList{}
	err = r.List(
		ctx,
		pvcs,
		internal.GetSinglePodListOptions(cluster, processGroup.ProcessGroupID)...)
	if err != nil {
		return err
	}
	if len(pvcs.Items) == 1 && pvcs.Items[0].DeletionTimestamp.IsZero() {
		logr.FromContextOrDiscard(ctx).Info("Deleting pvc", "name", pvcs.Items[0].Name)
		err = r.Delete(ctx, &pvcs.Items[0])
		if err != nil {
			deletionError = errors.Join(deletionError, fmt.Errorf("could not delete PVC: %w", err))
		}
	} else if len(pvcs.Items) > 1 {
		return fmt.Errorf(
			"multiple PVCs found for cluster %s, processGroupID %s",
			cluster.Name,
			processGroup.ProcessGroupID,
		)
	}

	service := &corev1.Service{}
	err = r.Get(ctx, client.ObjectKey{Name: podName, Namespace: cluster.Namespace}, service)
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}

	if err == nil && service.DeletionTimestamp.IsZero() {
		err = r.Delete(ctx, service)
		if err != nil {
			deletionError = errors.Join(
				deletionError,
				fmt.Errorf("could not delete Service: %w", err),
			)
		}
	}

	return deletionError
}

func confirmRemoval(
	ctx context.Context,
	logger logr.Logger,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (bool, error) {
	canBeIncluded := true

	podName := processGroup.GetPodName(cluster)
	pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, podName)
	// If we get an error different from not found we will return the error.
	if err != nil && !k8serrors.IsNotFound(err) {
		return false, err
	}

	// The Pod resource still exists, so we have to validate the deletion timestamp.
	if err == nil {
		if pod.DeletionTimestamp.IsZero() {
			logger.Info(
				"Waiting for process group to get torn down",
				"processGroupID",
				processGroup.ProcessGroupID,
				"pod",
				podName,
			)
			return false, fdberrors.ResourceNotDeleted{Resource: pod}
		}

		// Pod is in terminating state so we don't want to block, but we also don't want to include it
		canBeIncluded = false
	}

	pvc := &corev1.PersistentVolumeClaim{}
	err = r.Get(
		ctx,
		client.ObjectKey{Name: processGroup.GetPvcName(cluster), Namespace: cluster.Namespace},
		pvc,
	)
	if err != nil && !k8serrors.IsNotFound(err) {
		return false, err
	}

	if err == nil {
		if pvc.DeletionTimestamp.IsZero() {
			logger.Info(
				"Waiting for process group to get torn down",
				"processGroupID",
				processGroup.ProcessGroupID,
				"pod",
				podName,
			)
			return false, fdberrors.ResourceNotDeleted{Resource: pod}
		}

		// PVC is in terminating state so we don't want to block, but we also don't want to include it
		canBeIncluded = false
	}

	service := &corev1.Service{}
	err = r.Get(ctx, client.ObjectKey{Name: podName, Namespace: cluster.Namespace}, service)
	// If we get an error different from not found we will return the error.
	if err != nil && !k8serrors.IsNotFound(err) {
		return false, err
	}

	// The service resource still exists, so we have to validate the deletion timestamp.
	if err == nil {
		if service.DeletionTimestamp.IsZero() {
			logger.Info(
				"Waiting for process group to get torn down",
				"processGroupID",
				processGroup.ProcessGroupID,
				"service",
				podName,
			)
			return false, fdberrors.ResourceNotDeleted{Resource: service}
		}

		// Service is in terminating state so we don't want to block, but we also don't want to include it
		canBeIncluded = false
	}

	return canBeIncluded, nil
}

func includeProcessGroup(
	ctx context.Context,
	logger logr.Logger,
	r *FoundationDBClusterReconciler,
	status *fdbv1beta2.FoundationDBStatus,
	cluster *fdbv1beta2.FoundationDBCluster,
	removedProcessGroups map[fdbv1beta2.ProcessGroupID]bool,
	adminClient fdbadminclient.AdminClient,
) error {
	// Fetch the latest status to ensure the excluded server list is the latest one.
	currentExclusions, err := adminClient.GetExclusions()
	if err != nil {
		return err
	}

	// Update here for ready inclusion --> Check here
	var readyForInclusion map[fdbv1beta2.ProcessGroupID]time.Time
	readyForInclusionUpdates := map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction{}
	if cluster.GetSynchronizationMode() == fdbv1beta2.SynchronizationModeGlobal {
		var err error
		readyForInclusion, err = adminClient.GetReadyForInclusion(cluster.Spec.ProcessGroupIDPrefix)
		if err != nil {
			return err
		}
	}

	// In this step we will check if any of the "local" processes should be included.
	fdbProcessesToInclude, newProcessGroups := getProcessesToInclude(
		logger,
		cluster,
		removedProcessGroups,
		currentExclusions,
		readyForInclusion,
		readyForInclusionUpdates,
	)
	if cluster.GetSynchronizationMode() == fdbv1beta2.SynchronizationModeGlobal {
		err = adminClient.UpdateReadyForInclusion(readyForInclusionUpdates)
		if err != nil {
			return err
		}
	}

	if len(fdbProcessesToInclude) == 0 {
		// In case that the operator was removing a process group without exclusion.
		// We can update the process groups at this stage, as no other processes must be included.
		if len(cluster.Status.ProcessGroups) != len(newProcessGroups) && len(newProcessGroups) > 0 {
			cluster.Status.ProcessGroups = newProcessGroups
			return r.updateOrApply(ctx, cluster)
		}

		return nil
	}

	// Make sure it's safe to include processes.
	err = fdbstatus.CanSafelyIncludeProcesses(cluster, status, r.MinimumRecoveryTimeForInclusion)
	if err != nil {
		return err
	}

	// Make sure the inclusion are coordinated across multiple operator instances.
	err = r.takeLock(logger, cluster, "include removed process groups")
	if err != nil {
		return err
	}

	if cluster.GetSynchronizationMode() == fdbv1beta2.SynchronizationModeGlobal {
		pendingForInclusion, err := adminClient.GetPendingForInclusion("")
		if err != nil {
			return err
		}

		readyForInclusion, err = adminClient.GetReadyForInclusion("")
		if err != nil {
			return err
		}

		err = coordination.AllProcessesReady(
			logger,
			pendingForInclusion,
			readyForInclusion,
			r.GlobalSynchronizationWaitDuration,
		)
		if err != nil {
			return err
		}

		fdbProcessesToInclude, err = coordination.GetAddressesFromCoordinationState(
			logger,
			adminClient,
			readyForInclusion,
			true,
			true,
		)
		if err != nil {
			return err
		}

		fdbProcessesToInclude = filterAddressesToInclude(fdbProcessesToInclude, currentExclusions)
	}

	r.Recorder.Event(
		cluster,
		corev1.EventTypeNormal,
		"IncludingProcesses",
		fmt.Sprintf("Including removed processes: %v", fdbProcessesToInclude),
	)
	err = adminClient.IncludeProcesses(fdbProcessesToInclude)
	if err != nil {
		return err
	}

	// Reset the SecondsSinceLastRecovered since the operator just included some processes, which will cause a recovery.
	status.Cluster.RecoveryState.SecondsSinceLastRecovered = 0.0
	// Update the process group list and remove all removed and included process groups.
	cluster.Status.ProcessGroups = newProcessGroups

	return r.updateOrApply(ctx, cluster)
}

// filterAddressesToInclude will remove all addresses that are part of the fdbProcessesToInclude slice but are not excluded in FDB itself.
func filterAddressesToInclude(
	fdbProcessesToInclude []fdbv1beta2.ProcessAddress,
	excludedServers []fdbv1beta2.ProcessAddress,
) []fdbv1beta2.ProcessAddress {
	excludedServersMap := make(map[string]fdbv1beta2.None, len(excludedServers))
	for _, excludedServer := range excludedServers {
		excludedServersMap[excludedServer.String()] = fdbv1beta2.None{}
	}

	result := make([]fdbv1beta2.ProcessAddress, 0, len(fdbProcessesToInclude))
	for _, addr := range fdbProcessesToInclude {
		_, ok := excludedServersMap[addr.String()]
		if !ok {
			continue
		}

		result = append(result, addr)
	}

	return result
}

func getProcessesToInclude(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	removedProcessGroups map[fdbv1beta2.ProcessGroupID]bool,
	excludedServers []fdbv1beta2.ProcessAddress,
	readyForInclusion map[fdbv1beta2.ProcessGroupID]time.Time,
	readyForInclusionUpdates map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction,
) ([]fdbv1beta2.ProcessAddress, []*fdbv1beta2.ProcessGroupStatus) {
	fdbProcessesToInclude := make([]fdbv1beta2.ProcessAddress, 0)
	logger.V(1).
		Info("Get ProcessGroups to be included", "removedProcessGroups", removedProcessGroups, "excludedServers", excludedServers)

	if len(removedProcessGroups) == 0 {
		return fdbProcessesToInclude, cluster.Status.ProcessGroups
	}

	excludedServersMap := make(map[string]fdbv1beta2.None, len(excludedServers))
	for _, excludedServer := range excludedServers {
		excludedServersMap[excludedServer.String()] = fdbv1beta2.None{}
	}

	processGroups := cluster.Status.DeepCopy().ProcessGroups
	idx := 0
	for _, processGroup := range processGroups {
		if processGroup.IsMarkedForRemoval() && removedProcessGroups[processGroup.ProcessGroupID] {
			// Tester processes are not excluded, so there is no need to include them.
			if processGroup.ProcessClass == fdbv1beta2.ProcessClassTest {
				continue
			}

			foundInExcludedServerList := false
			exclusionString := processGroup.GetExclusionString()
			logger.V(1).
				Info("checking excluded processes", "exclusionString", exclusionString, "excludedServersMap", excludedServersMap)
			if _, ok := excludedServersMap[exclusionString]; ok {
				fdbProcessesToInclude = append(
					fdbProcessesToInclude,
					fdbv1beta2.ProcessAddress{StringAddress: exclusionString},
				)
				foundInExcludedServerList = true

				if _, ok := readyForInclusion[processGroup.ProcessGroupID]; !ok {
					readyForInclusionUpdates[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
				}
			}

			for _, pAddr := range processGroup.Addresses {
				// Ensure we include the process address if the removed process group is a log process as we are always
				// excluding the log process with locality and IP address when validating that the log process was
				// fully excluded. Otherwise, we might leave the IP address in the excluded list.
				if foundInExcludedServerList && processGroup.ProcessClass.IsLogProcess() {
					fdbProcessesToInclude = append(
						fdbProcessesToInclude,
						fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP(pAddr)},
					)
					continue
				}

				if _, ok := excludedServersMap[pAddr]; ok {
					fdbProcessesToInclude = append(
						fdbProcessesToInclude,
						fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP(pAddr)},
					)
					foundInExcludedServerList = true
					if _, ok := readyForInclusion[processGroup.ProcessGroupID]; !ok {
						readyForInclusionUpdates[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
					}
				}
			}

			// Tracks the time from when the process was started to be excluded until the process is fully excluded, which
			// means the process doesn't serve any roles anymore and it is safe to remove it.
			timeToFullExclusion := unknownDurationSeconds
			if !processGroup.ExclusionTimestamp.IsZero() {
				// If the removal timestamp is before the exclusion timestamp, we assume that the operator triggered
				// the exclusion. The exclusion duration is assumed to be the duration from the fdbv1beta2.ProcessIsMarkedAsExcluded
				// condition to the ExclusionTimestamp. If fdbv1beta2.ProcessIsMarkedAsExcluded is absent the removal
				// timestamp will be used. This is a heuristic, as the exclusion might get started at a later point or
				// eventually will be blocked for some time.
				if processGroup.RemovalTimestamp.Time.Before(processGroup.ExclusionTimestamp.Time) {
					// If the fdbv1beta2.ProcessIsMarkedAsExcluded condition is present we use this timestamp, as this
					// timestamp is set when a process has the `excluded` flag in the cluster status.
					markedAsExcluded := processGroup.GetConditionTime(
						fdbv1beta2.ProcessIsMarkedAsExcluded,
					)
					if markedAsExcluded != nil {
						timeToFullExclusion = float64(
							processGroup.RemovalTimestamp.Unix() - ptr.Deref(
								markedAsExcluded,
								0,
							),
						)
					} else {
						logger.V(1).Info("Missing fdbv1beta2.ProcessIsMarkedAsExcluded")
						// If the fdbv1beta2.ProcessIsMarkedAsExcluded condition is missing we use the removal timestamp
						// as the starting time. This is not perfect, but good enough for most cases.
						timeToFullExclusion = processGroup.ExclusionTimestamp.Sub(processGroup.RemovalTimestamp.Time).
							Seconds()
					}
				}

				processGroup.GetConditionTime(fdbv1beta2.ProcessIsMarkedAsExcluded)
			}

			logger.Info(
				"Removing process group from the process group list",
				"processGroupID",
				processGroup.ProcessGroupID,
				"removalDuration",
				getDurationIfPresent(processGroup.RemovalTimestamp),
				"timeToFullExclusion",
				timeToFullExclusion,
			)
			if !foundInExcludedServerList && !processGroup.ExclusionSkipped {
				// This means that the process is marked for exclusion and is also removed in the previous step but is missing
				// its entry in the excluded servers in the status. This should not throw an error as this will block the
				// inclusion for other processes, but we should have a record of this event happening in the logs.
				logger.Info(
					"processGroup should be included but is missing from excluded server list",
					"processGroupID",
					processGroup.ProcessGroupID,
				)
			}

			continue
		}

		processGroups[idx] = processGroup
		idx++
	}

	return fdbProcessesToInclude, processGroups[:idx]
}

// processGroupAddressesRemaining returns true if any of the process group's addresses
// (IP-based or locality-based) appear in remainingMap with a value of true, meaning the
// live exclude check could not confirm them fully excluded. Returns false when none
// of the addresses appear in the map, which is the normal case for groups that
// getAddressesToValidateBeforeRemoval already trusts as excluded.
func processGroupAddressesRemaining(
	processGroup *fdbv1beta2.ProcessGroupStatus,
	remainingMap map[string]bool,
) bool {
	if remaining, ok := remainingMap[processGroup.GetExclusionString()]; ok && remaining {
		return true
	}
	for _, addr := range processGroup.Addresses {
		if remaining, ok := remainingMap[addr]; ok && remaining {
			return true
		}
	}
	return false
}

// getDurationIfPresent will return the duration of the time since the input time. If the input time is nil
// or 0 it will return -1.0.
func getDurationIfPresent(input *metav1.Time) float64 {
	if !input.IsZero() {
		return time.Since(input.Time).Seconds()
	}

	return unknownDurationSeconds
}

func (r *FoundationDBClusterReconciler) getProcessGroupsToRemove(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	remainingMap map[string]bool,
	cordSet map[string]fdbv1beta2.None,
) (bool, bool, []*fdbv1beta2.ProcessGroupStatus) {
	allExcluded := true
	newExclusions := false
	processGroupsToRemove := make(
		[]*fdbv1beta2.ProcessGroupStatus,
		0,
		len(cluster.Status.ProcessGroups),
	)
	logger.V(1).Info("Get ProcessGroups to be removed.", "remainingMap", remainingMap)

	for _, processGroup := range cluster.Status.ProcessGroups {
		if !processGroup.IsMarkedForRemoval() {
			continue
		}

		if _, ok := cordSet[string(processGroup.ProcessGroupID)]; ok {
			logger.Info(
				"Block removal of Coordinator",
				"processGroupID",
				processGroup.ProcessGroupID,
			)
			allExcluded = false
			continue
		}

		// ProcessGroup is already marked as excluded we can add it to the processGroupsToRemove and skip further checks.
		// Exception: when getAddressesToValidateBeforeRemoval forced re-validation (because the process is missing
		// from the machine-readable status), any of its addresses with remainingMap[addr] == true means the live
		// exclude check could not confirm the process is fully excluded — so trust the live signal over the
		// possibly-stale ExclusionTimestamp. See https://github.com/FoundationDB/fdb-kubernetes-operator/issues/1912.
		if processGroup.IsExcluded() {
			if processGroupAddressesRemaining(processGroup, remainingMap) {
				logger.Info(
					"ExclusionTimestamp set but live exclude reports addresses still remaining; not removing",
					"processGroupID",
					processGroup.ProcessGroupID,
				)
				allExcluded = false
				continue
			}
			processGroupsToRemove = append(processGroupsToRemove, processGroup)
			continue
		}

		excluded, err := processGroup.AllAddressesExcluded(logger, remainingMap)
		if processGroup.ProcessClass != fdbv1beta2.ProcessClassTest && (!excluded || err != nil) {
			logger.Info(
				"Incomplete exclusion still present in removeProcessGroups step",
				"processGroupID",
				processGroup.ProcessGroupID,
				"error",
				err,
			)
			allExcluded = false
			continue
		}

		logger.Info(
			"Marking exclusion complete",
			"processGroupID",
			processGroup.ProcessGroupID,
			"addresses",
			processGroup.Addresses,
			"removalDuration",
			getDurationIfPresent(processGroup.RemovalTimestamp),
		)
		processGroup.SetExclude()
		processGroupsToRemove = append(processGroupsToRemove, processGroup)
		newExclusions = true
	}

	return allExcluded, newExclusions, processGroupsToRemove
}

func (r *FoundationDBClusterReconciler) removeProcessGroups(
	ctx context.Context,
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroupsToRemove []*fdbv1beta2.ProcessGroupStatus,
	terminatingProcessGroups []*fdbv1beta2.ProcessGroupStatus,
) map[fdbv1beta2.ProcessGroupID]bool {
	processGroupNames := make([]fdbv1beta2.ProcessGroupID, len(processGroupsToRemove))
	for i, processGroup := range processGroupsToRemove {
		processGroupNames[i] = processGroup.ProcessGroupID
	}

	r.Recorder.Event(
		cluster,
		corev1.EventTypeNormal,
		"RemovingProcesses",
		fmt.Sprintf("Removing process groups: %v", processGroupNames),
	)

	processGroups := append(processGroupsToRemove, terminatingProcessGroups...)
	for _, processGroup := range processGroups {
		logger.Info(
			"Removing resources for process group",
			"processGroupID",
			processGroup.ProcessGroupID,
			"removalDuration",
			getDurationIfPresent(processGroup.ExclusionTimestamp),
		)

		err := removeProcessGroup(logr.NewContext(ctx, logger), r, cluster, processGroup)
		if err != nil {
			logger.Error(
				err,
				"Error during remove process group",
				"processGroupID",
				processGroup.ProcessGroupID,
			)
			continue
		}
	}

	removedProcessGroups := make(map[fdbv1beta2.ProcessGroupID]bool)
	// We have to check if the currently removed process groups are completely removed.
	// In addition, we have to check if one of the terminating process groups has been cleaned up.
	for _, processGroup := range processGroups {
		include, err := confirmRemoval(ctx, logger, r, cluster, processGroup)
		if err != nil && !fdberrors.IsResourceNotDeleted(err) {
			logger.Error(
				err,
				"Error during confirm process group removal",
				"processGroupID",
				processGroup.ProcessGroupID,
			)
			continue
		}

		// Pods that are stuck in terminating shouldn't block reconciliation, but we also
		// don't want to include them since they have an unknown state.
		removedProcessGroups[processGroup.ProcessGroupID] = include
	}

	return removedProcessGroups
}

// getStatelessProcessGroups returns only the process groups whose process class only hosts stateless roles.
func getStatelessProcessGroups(
	processGroups []*fdbv1beta2.ProcessGroupStatus,
) []*fdbv1beta2.ProcessGroupStatus {
	result := make([]*fdbv1beta2.ProcessGroupStatus, 0, len(processGroups))
	for _, processGroup := range processGroups {
		if processGroup.ProcessClass.IsStateless() {
			result = append(result, processGroup)
		}
	}

	return result
}
