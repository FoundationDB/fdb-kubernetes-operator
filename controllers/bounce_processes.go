/*
 * bounce_processes.go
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
	"slices"
	"time"

	"k8s.io/utils/ptr"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/buggify"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/coordination"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbstatus"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/restarts"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

// bounceProcesses provides a reconciliation step for bouncing fdbserver processes.
type bounceProcesses struct{}

// reconcile runs the reconciler's work.
func (c bounceProcesses) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	if !ptr.Deref(cluster.Spec.AutomationOptions.KillProcesses, true) {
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
			// Skip this step if the status is not available and continue with the next steps, e.g. those that
			// only depend on Kubernetes resources.
			return &requeue{curError: err, delayedRequeue: true}
		}
	}

	// Fetch the processes that are ready for restart for the current cluster, we use that information to determine which
	// processes must be added to the set.
	var processesReadyForRestart map[fdbv1beta2.ProcessGroupID]time.Time
	var processesPendingForRestart map[fdbv1beta2.ProcessGroupID]time.Time
	globalSynchronizationMode := cluster.GetSynchronizationMode() == fdbv1beta2.SynchronizationModeGlobal
	if globalSynchronizationMode {
		processesReadyForRestart, err = adminClient.GetReadyForRestart(
			cluster.Spec.ProcessGroupIDPrefix,
		)
		if err != nil {
			return &requeue{curError: err}
		}

		processesPendingForRestart, err = adminClient.GetPendingForRestart(
			cluster.Spec.ProcessGroupIDPrefix,
		)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	currentMinimumUptime, addressMap, err := fdbstatus.GetMinimumUptimeAndAddressMap(
		logger,
		cluster,
		status,
		r.EnableRecoveryState,
	)
	if err != nil {
		return &requeue{curError: err}
	}

	// The pods are only required if the processes of a pinned cluster are restarted in-place, to decide if the upgrade is coordinated and to
	// check the monitors. They are fetched once and shared between those checks.
	var pods map[fdbv1beta2.ProcessGroupID]*corev1.Pod
	if cluster.UsePinnedMainContainerImage() && cluster.UpdatesSidecarInPlace() {
		pods, err = getPodsOfProcessGroups(ctx, r, cluster)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	coordinatedUpgrade := isCoordinatedUpgrade(cluster, pods)

	addresses, updatesReadyForRestart, updatesPendingForRestart, req := getProcessesReadyForRestart(
		logger,
		cluster,
		coordinatedUpgrade,
		addressMap,
		processesReadyForRestart,
		processesPendingForRestart,
	)
	if req != nil {
		return req
	}

	if globalSynchronizationMode && len(updatesPendingForRestart) > 0 {
		err = adminClient.UpdatePendingForRestart(updatesPendingForRestart)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	// Only perform the check if the cluster controller must be restarted if the cluster was up long enough. This is an
	// additional safety guard to reduce the risk of successive restarts in cases where unidirectional partitions occur.
	if currentMinimumUptime > r.MinimumRequiredUptimeCCBounce.Seconds() {
		// Check if the status contains unreachable tester processes. In this case the cluster controller must be restarted.
		// Otherwise the status will contain a message with "status_incomplete" and "unreachable_processes". Those messages
		// could block further actions like the check if a process is exclude and doesn't serve any roles.
		clusterControllerAddress := checkIfClusterControllerNeedsRestart(logger, cluster, status)
		if clusterControllerAddress != nil {
			logger.Info(
				"found unreachable tester processes in status which requires a cluster controller restart",
			)
			// Adding the same address twice is not a problem for the kill command, so we can just append the returned address.
			addresses = append(addresses, *clusterControllerAddress)
		}
	}

	if len(addresses) == 0 {
		return nil
	}

	logger.V(1).Info("processes that can be restarted", "addresses", addresses)

	// If the processes are restarted in-place with the binary that was staged by the sidecar, make sure that the monitors
	// will start this binary. A monitor that ignores the configuration would start the old binary again, which would lead
	// to a restart of the processes in every reconciliation.
	if coordinatedUpgrade && internal.MonitorMustUseStagedBinary(cluster) {
		req = r.checkMonitorsStartStagedBinary(logger, cluster, pods)
		if req != nil {
			return req
		}
	}

	// Check if the cluster can safely bounce processes.
	err = fdbstatus.CanSafelyBounceProcesses(
		currentMinimumUptime,
		float64(cluster.GetMinimumUptimeSecondsForBounce()),
		cluster.IsBeingUpgradedWithVersionIncompatibleVersion(),
		status,
	)
	if err != nil {
		r.Recorder.Event(cluster, corev1.EventTypeNormal, "NeedsBounce", err.Error())
		// Retry after we waited the minimum uptime or at least 15 seconds.
		delayTime := max(cluster.GetMinimumUptimeSecondsForBounce()-int(currentMinimumUptime), 15)

		return &requeue{
			message: err.Error(),
			delay:   time.Second * time.Duration(delayTime),
		}
	}

	var lockClient fdbadminclient.LockClient
	useLocks := cluster.ShouldUseLocks()
	if useLocks {
		lockClient, err = r.getLockClient(logger, cluster)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	version, err := fdbv1beta2.ParseFdbVersion(cluster.Spec.Version)
	if err != nil {
		return &requeue{curError: err}
	}

	upgrading := coordinatedUpgrade
	if useLocks && upgrading {
		processGroupIDs := make([]fdbv1beta2.ProcessGroupID, 0, len(cluster.Status.ProcessGroups))
		for _, processGroup := range cluster.Status.ProcessGroups {
			processGroupIDs = append(processGroupIDs, processGroup.ProcessGroupID)
		}

		logger.V(1).
			Info("adding processes to the pending upgrades", "processGroupIDs", processGroupIDs)
		err = lockClient.AddPendingUpgrades(version, processGroupIDs)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	if globalSynchronizationMode && len(updatesReadyForRestart) > 0 {
		err = adminClient.UpdateReadyForRestart(updatesReadyForRestart)
		if err != nil {
			return &requeue{curError: err}
		}
	}

	if useLocks {
		lockErr := lockClient.TakeLock()
		if lockErr != nil {
			return &requeue{curError: lockErr, delayedRequeue: true}
		}
	}

	if useLocks && upgrading {
		var req *requeue
		addresses, req = getAddressesForUpgrade(logger, r, status, lockClient, cluster, version)
		if req != nil {
			return req
		}
		if addresses == nil {
			return &requeue{
				curError: fmt.Errorf(
					"unknown error when getting addresses that are ready for upgrade",
				),
			}
		}
	}

	// When the cluster is being upgraded, we use the same synchronization mode as before.
	if globalSynchronizationMode && !upgrading {
		pendingForRestart, err := adminClient.GetPendingForRestart("")
		if err != nil {
			return &requeue{curError: err, delayedRequeue: true}
		}

		readyForRestart, err := adminClient.GetReadyForRestart("")
		if err != nil {
			return &requeue{curError: err, delayedRequeue: true}
		}

		err = coordination.AllProcessesReady(
			logger,
			pendingForRestart,
			readyForRestart,
			r.GlobalSynchronizationWaitDuration,
		)
		if err != nil {
			waitTimeError := &coordination.WaitTimeError{}
			if errors.As(err, waitTimeError) {
				return &requeue{
					curError:       err,
					delayedRequeue: true,
					delay:          waitTimeError.GetWaitTime(),
				}
			}

			return &requeue{curError: err, delayedRequeue: true}
		}

		addresses = coordination.GetAddressesFromStatus(logger, status, readyForRestart)
		logger.Info("Addresses from status", "addresses", addresses)
	}

	filteredAddresses, removedAddresses := buggify.FilterIgnoredProcessGroups(
		cluster,
		addresses,
		status,
	)
	if removedAddresses {
		addresses = filteredAddresses
	}

	if len(filteredAddresses) == 0 {
		return nil
	}

	// Without a clean bounce only a version incompatible upgrade gets here, see CanSafelyBounceProcesses.
	if !ptr.Deref(status.Cluster.BounceImpact.CanCleanBounce, true) {
		message := fmt.Sprintf(
			"Bouncing processes before the last recovery is complete, current recovery state: %s",
			status.Cluster.RecoveryState.Name,
		)
		logger.Info(message)
		r.Recorder.Event(cluster, corev1.EventTypeNormal, "BounceDuringRecovery", message)
	}

	logger.Info("Bouncing processes", "addresses", addresses, "upgrading", upgrading)
	r.Recorder.Event(
		cluster,
		corev1.EventTypeNormal,
		"BouncingProcesses",
		fmt.Sprintf("Bouncing processes: %v", addresses),
	)
	if upgrading {
		// When upgrading, we want to issue two restart commands to increase the probability that we are restarting all
		// processes in the cluster.
		err = adminClient.KillProcessesForUpgrade(addresses)
	} else {
		clearErr := adminClient.ClearReadyForRestart()
		if clearErr != nil {
			logger.Info(
				"Could not remove ready entries for restart, will continue with restart",
				"error",
				clearErr.Error(),
			)
		}
		err = adminClient.KillProcesses(addresses)
	}

	if err != nil {
		return &requeue{curError: err}
	}

	// Reset the SecondsSinceLastRecovered since the operator just restarted some processes, which could cause a recovery.
	status.Cluster.RecoveryState.SecondsSinceLastRecovered = 0.0

	// If the cluster was upgraded we will requeue and let the update_status command set the correct version.
	// Updating the version in this method has the drawback that we upgrade the version independent of the success
	// of the kill command. The kill command is not reliable, which means that some kill request might not be
	// delivered and the return value will still not contain any error.
	if upgrading {
		return &requeue{message: "fetch latest status after upgrade"}
	}

	return nil
}

// checkMonitorsStartStagedBinary checks that the monitors of all Pods report that they start the binary that was staged by
// the sidecar for the version of the cluster. This is a safety check: the monitor reports the directory of the binary in the
// Pod annotations once it accepted the configuration. A monitor that doesn't support the options that make it use the staged
// binary would ignore them, accept the configuration and start the old binary after the restart. If a monitor doesn't start
// the staged binary the restart is skipped and an event is emitted.
func (r *FoundationDBClusterReconciler) checkMonitorsStartStagedBinary(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	pods map[fdbv1beta2.ProcessGroupID]*corev1.Pod,
) *requeue {
	binaryDirs := make(map[fdbv1beta2.ProcessGroupID]string, len(cluster.Status.ProcessGroups))
	var missingBinaryDir []fdbv1beta2.ProcessGroupID
	for _, processGroup := range cluster.Status.ProcessGroups {
		// Ignore process groups that are not part of the restart.
		if processGroup.IsMarkedForRemoval() ||
			processGroup.GetConditionTime(fdbv1beta2.ResourcesTerminating) != nil ||
			processGroup.GetConditionTime(fdbv1beta2.MissingPod) != nil ||
			processGroup.GetConditionTime(fdbv1beta2.PodPending) != nil ||
			processGroup.GetConditionTime(fdbv1beta2.MissingProcesses) != nil {
			continue
		}

		pod, ok := pods[processGroup.ProcessGroupID]
		if !ok {
			continue
		}

		// This is a safety check, if the binary of the monitor can't be verified the restart is skipped.
		podClient, message := r.getPodClient(cluster, pod)
		if podClient == nil {
			return &requeue{
				message: fmt.Sprintf(
					"could not get the Pod client of process group %s to check the binary of the monitor: %s",
					processGroup.ProcessGroupID,
					message,
				),
				delay: 30 * time.Second,
			}
		}

		substitutions, err := podClient.GetVariableSubstitutions()
		if err != nil {
			return &requeue{
				curError: fmt.Errorf(
					"could not get the variable substitutions of process group %s to check the binary of the monitor: %w",
					processGroup.ProcessGroupID,
					err,
				),
				delayedRequeue: true,
			}
		}

		// The monitor reports the directory when it accepted a configuration. As long as it's not reported, the
		// binary of the monitor can't be verified and the restart is skipped.
		binaryDir, ok := substitutions[fdbv1beta2.EnvNameBinaryDir]
		if !ok {
			missingBinaryDir = append(missingBinaryDir, processGroup.ProcessGroupID)
			continue
		}

		binaryDirs[processGroup.ProcessGroupID] = binaryDir
	}

	if len(missingBinaryDir) > 0 {
		slices.Sort(missingBinaryDir)
		logger.Info("Skip restart because monitors don't report the binary directory",
			"processGroupIDs", missingBinaryDir)

		return &requeue{
			message: fmt.Sprintf(
				"waiting for the monitors of the process groups %v to report the directory of the binary",
				missingBinaryDir,
			),
			delay: 30 * time.Second,
		}
	}

	wrongProcessGroups := getProcessGroupsWithoutStagedBinary(cluster, binaryDirs)
	if len(wrongProcessGroups) == 0 {
		return nil
	}

	message := fmt.Sprintf(
		"The monitor of the process groups %v doesn't start the binary that was staged for version %s, skipping the restart. "+
			"The main container image is pinned to version %s, the monitor might not support the configuration to start the staged binary. "+
			"Consider setting the annotation %s on the cluster.",
		wrongProcessGroups,
		cluster.Spec.Version,
		cluster.GetMonitorVersion(),
		fdbv1beta2.DisableSharedBinaryConfigAnnotation,
	)
	logger.Info(
		"Skip restart because monitors don't start the staged binary",
		"processGroupIDs", wrongProcessGroups,
		"expectedBinaryDir", internal.GetSharedBinaryDirectory(cluster.Spec.Version),
	)
	r.Recorder.Event(cluster, corev1.EventTypeWarning, "MonitorNotUsingStagedBinary", message)

	return &requeue{message: message, delay: 30 * time.Second}
}

// getProcessGroupsWithoutStagedBinary returns the process groups where the monitor reports a binary directory that is
// not the directory of the staged binary for the version of the cluster. The result is sorted.
func getProcessGroupsWithoutStagedBinary(
	cluster *fdbv1beta2.FoundationDBCluster,
	binaryDirs map[fdbv1beta2.ProcessGroupID]string,
) []fdbv1beta2.ProcessGroupID {
	expectedBinaryDir := internal.GetSharedBinaryDirectory(cluster.Spec.Version)
	var result []fdbv1beta2.ProcessGroupID
	for processGroupID, binaryDir := range binaryDirs {
		if binaryDir != expectedBinaryDir {
			result = append(result, processGroupID)
		}
	}

	slices.Sort(result)

	return result
}

// getPodsOfProcessGroups returns the Pods of all process groups that are not marked for removal. Process groups without
// a Pod are not part of the result.
func getPodsOfProcessGroups(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
) (map[fdbv1beta2.ProcessGroupID]*corev1.Pod, error) {
	pods := make(map[fdbv1beta2.ProcessGroupID]*corev1.Pod, len(cluster.Status.ProcessGroups))
	for _, processGroup := range cluster.Status.ProcessGroups {
		if processGroup.IsMarkedForRemoval() {
			continue
		}

		pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, processGroup.GetPodName(cluster))
		if err != nil {
			if k8serrors.IsNotFound(err) {
				continue
			}

			return nil, fmt.Errorf(
				"could not get Pod of process group %s: %w",
				processGroup.ProcessGroupID,
				err,
			)
		}

		pods[processGroup.ProcessGroupID] = pod
	}

	return pods, nil
}

// isCoordinatedUpgrade returns true if all processes of the cluster must be restarted at the same time, to upgrade the
// cluster. The processes of all clusters, e.g. in a multi-region setup, are registered as pending upgrades and are
// restarted with a single restart command, which reduces the number of recoveries.
//
// This is the case for version incompatible upgrades and for protocol compatible upgrades where the processes are
// restarted in-place, which is the case if the main container image is pinned. The decision is based on the Pods and not
// on the conditions of the process groups: Pods only become capable of starting the staged binary and never lose this
// capability, so the decision doesn't change back and forth during an upgrade. Only the annotation that disables the
// shared binary config, or a new Pod that is created capable, can change it.
//
// If the monitor supports the option to start the staged binary in the process configuration, all Pods are capable. For
// older monitors the Pods must use the launcher that starts the staged binary. As long as a Pod doesn't use it, e.g. for
// the first patch upgrade, the Pods are replaced with a rolling update and the processes are not restarted in-place.
func isCoordinatedUpgrade(
	cluster *fdbv1beta2.FoundationDBCluster,
	pods map[fdbv1beta2.ProcessGroupID]*corev1.Pod,
) bool {
	if cluster.IsBeingUpgradedWithVersionIncompatibleVersion() {
		return true
	}

	if !cluster.UpdatesSidecarInPlace() {
		return false
	}

	if cluster.MonitorSupportsSharedBinaryConfig() {
		return true
	}

	for _, pod := range pods {
		if !internal.PodUsesSharedBinaryLauncher(pod) {
			return false
		}
	}

	return true
}

// getProcessesReadyForRestart returns a slice of process addresses that can be restarted. If addresses are missing or not all processes
// have the latest configuration this method will return a requeue struct with more details.
func getProcessesReadyForRestart(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	coordinatedUpgrade bool,
	addressMap map[fdbv1beta2.ProcessGroupID][]fdbv1beta2.ProcessAddress,
	processesReadyForRestart map[fdbv1beta2.ProcessGroupID]time.Time,
	processesPendingForRestart map[fdbv1beta2.ProcessGroupID]time.Time,
) ([]fdbv1beta2.ProcessAddress, map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction, map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction, *requeue) {
	addresses := make([]fdbv1beta2.ProcessAddress, 0, len(cluster.Status.ProcessGroups))
	allSynced := true
	var missingAddress []fdbv1beta2.ProcessGroupID
	updatesReadyForRestart := map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction{}
	updatesPendingForRestart := map[fdbv1beta2.ProcessGroupID]fdbv1beta2.UpdateAction{}

	filterConditions := restarts.GetFilterConditions(cluster)
	missingProcesses := map[fdbv1beta2.ProcessClass]int{}
	markedForRemoval := map[fdbv1beta2.ProcessClass]int{}
	for _, processGroup := range cluster.Status.ProcessGroups {
		// Ignore tester processes in this reconciler as tester processes cannot be restarted with the kill command.
		if processGroup.ProcessClass == fdbv1beta2.ProcessClassTest {
			continue
		}

		// Skip process groups that are stuck in terminating. Such a case could represent a kubelet in an unavailable/stuck
		// state.
		if processGroup.GetConditionTime(fdbv1beta2.ResourcesTerminating) != nil {
			continue
		}

		// We have to count the marked for removal processes in addition to the other process groups. The reason for this
		// is that a process groups that is marked for removal will require the operator to spin up an additional process group.
		// This means as long as we have at least one process group that is marked for removal we have more process groups
		// than the cluster.GetProcessCountsWithDefaults() will return. The total number of process groups will be the result
		// of cluster.GetProcessCountsWithDefaults() + the number of process groups marked for removal.
		if processGroup.IsMarkedForRemoval() {
			markedForRemoval[processGroup.ProcessClass]++
			// If the cluster is upgraded in a coordinated way we want to add the excluded processes to the list of
			// processes that should be restarted, to make sure we restart all processes in the cluster.
			if coordinatedUpgrade && processGroup.IsExcluded() {
				logger.Info(
					"adding process group that is marked for exclusion to list of restarted processes",
					"processGroupID",
					processGroup.ProcessGroupID,
				)
				addresses = append(addresses, addressMap[processGroup.ProcessGroupID]...)
				if _, ok := processesReadyForRestart[processGroup.ProcessGroupID]; !ok {
					updatesReadyForRestart[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
				}
				if _, ok := processesPendingForRestart[processGroup.ProcessGroupID]; !ok {
					updatesPendingForRestart[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
				}

				continue
			}
		}

		// Check if the processes should be ignored.
		if restarts.ShouldBeIgnoredBecauseMissing(logger, cluster, processGroup) {
			missingProcesses[processGroup.ProcessClass]++
			continue
		}

		// If any of the processes that should not be skipped are not having an updated ConfigMap, we should be waiting
		// for the config to be propagated.
		if processGroup.GetConditionTime(fdbv1beta2.IncorrectConfigMap) != nil {
			allSynced = false
			logger.Info(
				"Waiting for dynamic Pod config update",
				"processGroupID",
				processGroup.ProcessGroupID,
			)
		}

		if !processGroup.MatchesConditions(filterConditions) {
			logger.V(1).
				Info("ignore process group with non matching conditions", "processGroupID", processGroup.ProcessGroupID, "expectedConditions", filterConditions, "currentConditions", processGroup.ProcessGroupConditions)
			continue
		}

		if _, ok := processesPendingForRestart[processGroup.ProcessGroupID]; !ok {
			updatesPendingForRestart[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
		}

		if addressMap[processGroup.ProcessGroupID] == nil {
			missingAddress = append(missingAddress, processGroup.ProcessGroupID)
			continue
		}

		addresses = append(addresses, addressMap[processGroup.ProcessGroupID]...)
		if _, ok := processesReadyForRestart[processGroup.ProcessGroupID]; !ok {
			updatesReadyForRestart[processGroup.ProcessGroupID] = fdbv1beta2.UpdateActionAdd
		}
	}

	if len(missingAddress) > 0 {
		return nil, nil, updatesPendingForRestart, &requeue{
			message:        fmt.Sprintf("could not find address for processes: %s", missingAddress),
			delayedRequeue: true,
		}
	}

	if !allSynced {
		return nil, nil, updatesPendingForRestart, &requeue{
			message:        "Waiting for config map to sync to all pods",
			delayedRequeue: true,
		}
	}

	// Only if the cluster is upgraded with an incompatible version or the processes are restarted in-place for a patch
	// upgrade we have to make sure that all processes are ready to be restarted. In the case of a patch upgrade where
	// the Pods are replaced we will be recreating the Pods anyway without this bounce step.
	if coordinatedUpgrade {
		err := checkIfEnoughProcessesAreRunning(
			logger,
			cluster,
			len(addresses),
			missingProcesses,
			markedForRemoval,
		)
		// If not all processes are ready to restart we will block the upgrade and delay it.
		if err != nil {
			return nil, nil, nil, &requeue{
				message:        err.Error(),
				delay:          5 * time.Second,
				delayedRequeue: true,
			}
		}
	}

	return addresses, updatesReadyForRestart, updatesPendingForRestart, nil
}

// getUpgradeAddressesFromStatus will return the processes that can be upgraded and all the processes that are not ready to be upgraded.
func getUpgradeAddressesFromStatus(
	logger logr.Logger,
	status *fdbv1beta2.FoundationDBStatus,
	pendingUpgrades map[fdbv1beta2.ProcessGroupID]bool,
	version string,
) ([]fdbv1beta2.ProcessAddress, []string) {
	notReadyProcesses := make([]string, 0)
	addresses := make([]fdbv1beta2.ProcessAddress, 0, len(status.Cluster.Processes))
	for _, process := range status.Cluster.Processes {
		// Ignore any tester processes as those are not restarted with the kill command.
		if process.ProcessClass == fdbv1beta2.ProcessClassTest {
			continue
		}

		processID, ok := process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey]
		if !ok {
			logger.Info(
				"Ignore process with missing locality field",
				"address",
				process.Address.String(),
			)
			continue
		}

		if process.Version == version {
			continue
		}

		if pendingUpgrades[fdbv1beta2.ProcessGroupID(processID)] {
			addresses = append(addresses, process.Address)
			continue
		}

		notReadyProcesses = append(notReadyProcesses, processID)
	}

	return addresses, notReadyProcesses
}

// getAddressesForUpgrade checks that all processes in a cluster are ready to be
// upgraded and returns the full list of addresses.
func getAddressesForUpgrade(
	logger logr.Logger,
	r *FoundationDBClusterReconciler,
	status *fdbv1beta2.FoundationDBStatus,
	lockClient fdbadminclient.LockClient,
	cluster *fdbv1beta2.FoundationDBCluster,
	version fdbv1beta2.Version,
) ([]fdbv1beta2.ProcessAddress, *requeue) {
	pendingUpgrades, err := lockClient.GetPendingUpgrades(version)
	if err != nil {
		return nil, &requeue{curError: err}
	}

	// We don't want to check for fault tolerance here to make sure the operator is able to restart processes if some
	// processes were restarted before the operator issued the cluster wide restart. For version incompatible upgrades
	// that would mean that the processes restarted earlier are not part of the cluster anymore leading to a fault tolerance
	// drop.
	if !status.Client.DatabaseStatus.Available {
		r.Recorder.Event(
			cluster,
			corev1.EventTypeNormal,
			"UpgradeRequeued",
			"Database is unavailable",
		)
		return nil, &requeue{message: "Deferring upgrade until database is available"}
	}

	addresses, notReadyProcesses := getUpgradeAddressesFromStatus(
		logger,
		status,
		pendingUpgrades,
		version.String(),
	)
	if len(notReadyProcesses) > 0 {
		logger.Info(
			"Deferring upgrade until all processes are ready to be upgraded",
			"remainingProcesses",
			notReadyProcesses,
		)
		message := fmt.Sprintf("Waiting for processes to be updated: %v", notReadyProcesses)
		r.Recorder.Event(cluster, corev1.EventTypeNormal, "UpgradeRequeued", message)
		return nil, &requeue{message: message}
	}
	err = lockClient.ClearPendingUpgrades()
	if err != nil {
		return nil, &requeue{curError: err}
	}

	return addresses, nil
}

// checkIfClusterControllerNeedsRestart checks if the cluster controller must be restarted. There are a few cases where
// this might be required. One case is when at least on tester process is running in the cluster and that tester process
// fails. Currently this leads to the cluster controller reporting unreachable processes and the status incomplete message.
// Having those messages in the cluster's machine-readable status could block some operations of the operator and the
// solution to that is to restart the cluster controller process. If the FDB version supports to remove the old tester
// worker automatically this step will return no processes to be restarted.
func checkIfClusterControllerNeedsRestart(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
) *fdbv1beta2.ProcessAddress {
	runningVersion, err := fdbv1beta2.ParseFdbVersion(cluster.GetRunningVersion())
	if err != nil {
		logger.Error(err, "could not parse running version in checkIfClusterControllerNeedsRestart")
		return nil
	}

	// If the cluster controller automatically removes the dead tester processes, the operator can skip any further work.
	if runningVersion.AutomaticallyRemovesDeadTesterProcesses() {
		return nil
	}

	// If the status contains no cluster messages we can skip further check.
	if len(status.Cluster.Messages) == 0 {
		return nil
	}

	var containsUnreachableProcessesMessage, containsStatusIncompleteMessage bool
	var unreachableProcesses []fdbv1beta2.FoundationDBUnreachableProcess

	for _, message := range status.Cluster.Messages {
		if message.Name == "status_incomplete" {
			containsStatusIncompleteMessage = true
			continue
		}

		if message.Name == "unreachable_processes" {
			containsUnreachableProcessesMessage = true
			unreachableProcesses = message.UnreachableProcesses
			continue
		}
	}

	// If no unreachable process message and no status incomplete message is present, we can skip further checks.
	if !containsUnreachableProcessesMessage && !containsStatusIncompleteMessage ||
		len(unreachableProcesses) == 0 {
		return nil
	}

	// Convert the slice of unreachable processes into a set for faster access.
	unreachableProcessesSet := map[string]fdbv1beta2.None{}
	for _, unreachableProcess := range unreachableProcesses {
		unreachableProcessesSet[unreachableProcess.Address] = fdbv1beta2.None{}
	}

	var clusterControllerAddress fdbv1beta2.ProcessAddress
	var foundClusterController bool
	var unreachableProcessContainsTester bool
	// We have to validate if at least one tester process is unreachable. In this case we have to restart the cluster
	// controller. This will cause a recovery and the missing tester process will be removed from the list of unreachable
	// processes.
	for _, process := range status.Cluster.Processes {
		if process.ProcessClass == fdbv1beta2.ProcessClassTest {
			if _, ok := unreachableProcessesSet[process.Address.String()]; ok {
				unreachableProcessContainsTester = true
			}
			continue
		}

		if foundClusterController {
			continue
		}

		for _, role := range process.Roles {
			if fdbv1beta2.ProcessRole(role.Role) == fdbv1beta2.ProcessRoleClusterController {
				clusterControllerAddress = process.Address
				foundClusterController = true
				continue
			}
		}
	}

	// Only return the cluster controller address if at least one tester process was part of the unreachable processes list.
	if unreachableProcessContainsTester {
		return &clusterControllerAddress
	}

	return nil
}

// checkIfEnoughProcessesAreRunning will check if enough processes are reporting to allow the upgrade steps to proceed. This will also account for cases where more than one process is running per pod.
func checkIfEnoughProcessesAreRunning(
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	addressCount int,
	missingProcesses map[fdbv1beta2.ProcessClass]int,
	markedForRemoval map[fdbv1beta2.ProcessClass]int,
) error {
	counts, err := cluster.GetProcessCountsWithDefaults()
	if err != nil {
		return err
	}

	// If we upgrade the cluster wait until all processes are ready for the restart. We don't want to block the restart
	// if some processes are already upgraded e.g. in the case of version compatible upgrades and we also don't want to
	// block the restart command if a process is missing longer than the specified GetIgnoreMissingProcessesSeconds.
	// Those checks should ensure we only run the restart command if all processes that have to be restarted and are connected
	// to cluster are ready to be restarted.
	var expectedProcesses int
	for processClass, count := range counts.Map() {
		// If more than a single process should be running in the pod, we have to account for that. The multiplier will
		// be adjust below to match the servers per pod for storage or log processes.
		multiplier := 1
		if processClass.IsLogProcess() {
			multiplier = cluster.GetLogServersPerPod()
		} else if processClass == fdbv1beta2.ProcessClassStorage {
			multiplier = cluster.GetStorageServersPerPod()
		}

		expectedProcesses += (count - missingProcesses[processClass] + markedForRemoval[processClass]) * multiplier
	}

	// If not all processes are ready to restart we will block the upgrade and delay it.
	if expectedProcesses > addressCount {
		logger.Info(
			"delay bounce as not all processes are ready to be bounced for upgrade",
			"expectedProcesses",
			expectedProcesses,
			"addresses",
			addressCount,
		)
		return fmt.Errorf(
			"expected %d processes, got %d processes ready to restart",
			expectedProcesses,
			addressCount,
		)
	}

	return nil
}
