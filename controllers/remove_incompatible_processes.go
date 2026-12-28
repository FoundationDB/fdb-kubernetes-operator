/*
 * remove_incompatible_processes.go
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
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-logr/logr"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/podmanager"
)

// removeIncompatibleProcesses is a reconciler that will restart incompatible fdbserver processes, this can happen
// during an upgrade when the kill command doesn't reach all processes, see: https://github.com/FoundationDB/fdb-kubernetes-operator/issues/1281
type removeIncompatibleProcesses struct{}

// reconcile runs the reconciler's work.
func (c removeIncompatibleProcesses) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	err := processIncompatibleProcesses(ctx, r, logger, cluster, status)

	if err != nil {
		return &requeue{curError: err, delay: 15 * time.Second, delayedRequeue: true}
	}

	return nil
}

func processIncompatibleProcesses(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	status *fdbv1beta2.FoundationDBStatus,
) error {
	if !r.EnableRestartIncompatibleProcesses {
		logger.Info("skipping disabled subreconciler")
		return nil
	}

	if !cluster.Status.Configured {
		logger.Info("waiting for cluster to be configured")
		return nil
	}

	if cluster.IsBeingUpgraded() {
		logger.Info(
			"waiting for cluster to be upgraded before checking for incompatible connections",
		)
		return nil
	}

	// If the status is not cached, we have to fetch it.
	if status == nil {
		adminClient, err := r.getAdminClient(logger, cluster)
		if err != nil {
			return err
		}
		defer func() {
			_ = adminClient.Close()
		}()

		status, err = getDatabaseStatus(ctx, adminClient)
		if err != nil {
			return err
		}
	}

	if len(status.Cluster.IncompatibleConnections) == 0 {
		return nil
	}

	logger.Info(
		"incompatible connections",
		"incompatibleConnections",
		status.Cluster.IncompatibleConnections,
	)

	incompatibleConnections := parseIncompatibleConnections(logger, status, cluster)
	incompatiblePods := make([]*corev1.Pod, 0, len(incompatibleConnections))
	for _, processGroup := range cluster.Status.ProcessGroups {
		pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, processGroup.GetPodName(cluster))
		// If a Pod is not found ignore it for now.
		if err != nil {
			logger.V(1).Info("Could not find Pod for process group ID",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		if !pod.DeletionTimestamp.IsZero() {
			logger.V(1).Info("Skipping Pod that is already marked for deletion",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		// The process group can still have the address of an earlier Pod, and the cluster status can report that address
		// as incompatible after the new Pod is there. Only the addresses of the current Pod count.
		addresses := podmanager.GetPublicIPs(pod, logger)
		if isIncompatible(incompatibleConnections, addresses) {
			logger.Info(
				"recreate Pod for process group with incompatible version",
				"processGroupID",
				processGroup.ProcessGroupID,
				"address",
				addresses,
			)
			incompatiblePods = append(incompatiblePods, pod)
		}
	}

	// Do an unsafe update of the Pods since they are not reachable anyway
	return r.PodLifecycleManager.UpdatePods(ctx, r, cluster, incompatiblePods, true)
}

// parseIncompatibleConnections parses the incompatible connections string slice to a map and removes all false reported incompatible processes.
// If a process is still part of the cluster status we can assume it's not an incompatible process.
func parseIncompatibleConnections(
	logger logr.Logger,
	status *fdbv1beta2.FoundationDBStatus,
	cluster *fdbv1beta2.FoundationDBCluster,
) map[string]fdbv1beta2.None {
	processAddressMap := map[string]fdbv1beta2.None{}
	for _, process := range status.Cluster.Processes {
		if !cluster.ProcessSharesDC(process) {
			continue
		}
		processAddressMap[process.Address.MachineAddress()] = fdbv1beta2.None{}
	}

	result := make(map[string]fdbv1beta2.None)
	for _, incompatibleAddress := range status.Cluster.IncompatibleConnections {
		address, err := fdbv1beta2.ParseProcessAddress(incompatibleAddress)
		if err != nil {
			logger.Error(
				err,
				"could not parse address in incompatible connections",
				"address",
				incompatibleAddress,
			)
			continue
		}

		if _, ok := processAddressMap[address.MachineAddress()]; ok {
			logger.V(1).
				Info("Ignore incompatible connection with process being part of the process list", "address", address)
			continue
		}

		result[address.MachineAddress()] = fdbv1beta2.None{}
	}

	return result
}

// isIncompatible checks if one of the addresses is in the list of incompatible connections.
func isIncompatible(
	incompatibleConnections map[string]fdbv1beta2.None,
	addresses []string,
) bool {
	for _, address := range addresses {
		// A Pod without an address has an empty string in its list of addresses.
		if address == "" {
			continue
		}

		if _, ok := incompatibleConnections[address]; ok {
			return true
		}
	}

	return false
}
