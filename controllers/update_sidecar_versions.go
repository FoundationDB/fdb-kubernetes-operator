/*
 * update_sidecar_versions.go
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

	"github.com/go-logr/logr"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"

	corev1 "k8s.io/api/core/v1"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
)

// updateSidecarVersions provides a reconciliation step for upgrading the
// sidecar.
type updateSidecarVersions struct{}

// reconcile runs the reconciler's work.
func (updateSidecarVersions) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	_ *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	updatesSidecarInPlace := cluster.UpdatesSidecarInPlace()
	usesPinnedImage := cluster.UsePinnedMainContainerImage()

	var upgraded int
	var errs []error
	for _, processGroup := range cluster.Status.ProcessGroups {
		if processGroup.GetConditionTime(fdbv1beta2.ResourcesTerminating) != nil {
			logger.V(1).Info("Ignore process group that is stuck terminating",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		// A Pod that is created before the running version is updated misses the update of its sidecar.
		missedUpgrade := processGroup.GetConditionTime(fdbv1beta2.MissingProcesses) != nil &&
			processGroup.GetConditionTime(fdbv1beta2.IncorrectSidecarImage) != nil
		// Without an upgrade and without a pinned main container image the updatePods reconciler rolls out the new sidecar
		// image for all other Pods.
		if !updatesSidecarInPlace && !usesPinnedImage && !missedUpgrade {
			continue
		}

		pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, processGroup.GetPodName(cluster))
		// If a Pod is not found ignore it for now.
		if err != nil {
			logger.V(1).Info("Could not find Pod for process group ID",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		if !pod.DeletionTimestamp.IsZero() {
			logger.V(1).Info("Ignore Pod that is already marked for deletion",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		if internal.GetImageType(pod) != cluster.DesiredImageType() {
			logger.V(1).Info("Ignore process group with the wrong image type",
				"processGroupID", processGroup.ProcessGroupID)
			continue
		}

		if !updatesSidecarInPlace &&
			(!missedUpgrade || !needsBinariesFromSidecar(cluster, pod)) {
			// If the main container image is pinned, the sidecar image is not part of the Pod spec hash, which means a change
			// of the sidecar image, e.g. a changed image config, is never rolled out by recreating the Pods. In this case the
			// sidecar image must be converged in-place, independent of an ongoing upgrade. Otherwise the updatePods reconciler
			// rolls out the new sidecar image.
			if !usesPinnedImage {
				continue
			}

			// Pods that are replaced or recreated because of a changed Pod spec, e.g. because the pinned main container image
			// is changed, get the correct sidecar image when they are recreated.
			if processGroup.GetConditionTime(fdbv1beta2.IncorrectPodSpec) != nil {
				logger.V(1).Info("Ignore process group that will be recreated",
					"processGroupID", processGroup.ProcessGroupID)
				continue
			}
		}

		updated, err := updateSidecarImage(ctx, r, logger, cluster, processGroup, pod)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		if updated {
			upgraded++
		}
	}

	if upgraded > 0 {
		r.Recorder.Event(
			cluster,
			corev1.EventTypeNormal,
			"SidecarUpgraded",
			fmt.Sprintf(
				"New version: %s, number of sidecars upgraded: %d",
				cluster.Spec.Version,
				upgraded,
			),
		)
	}

	if len(errs) > 0 {
		return &requeue{
			curError: errors.Join(errs...),
		}
	}

	return nil
}

// needsBinariesFromSidecar returns true if the main container of the Pod was created for a version that is not protocol
// compatible with the desired version. Outside of an upgrade and without a pinned main container image such a Pod without
// a process was created after the processes were restarted for an upgrade and before the running version was updated. A
// pinned image can have such a version outside of an upgrade too. With the unified image the main container can't start a
// process before the updated sidecar provides the binaries of the new version, and the updatePods reconciler doesn't
// recreate a Pod whose main container never loaded its configuration.
func needsBinariesFromSidecar(
	cluster *fdbv1beta2.FoundationDBCluster,
	pod *corev1.Pod,
) bool {
	desiredVersion, err := fdbv1beta2.ParseFdbVersion(cluster.Spec.Version)
	if err != nil {
		return false
	}

	for _, container := range pod.Spec.Containers {
		if container.Name != fdbv1beta2.SidecarContainerName {
			continue
		}

		idx := slices.Index(container.Args, "--main-container-version")
		if idx < 0 || idx+1 >= len(container.Args) {
			return false
		}

		mainContainerVersion, err := fdbv1beta2.ParseFdbVersion(container.Args[idx+1])

		return err == nil && !mainContainerVersion.IsProtocolCompatible(desiredVersion)
	}

	return false
}

func updateSidecarImage(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	logger logr.Logger,
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
	pod *corev1.Pod,
) (bool, error) {
	image, err := internal.GetSidecarImage(cluster, processGroup.ProcessClass)
	if err != nil {
		return false, err
	}

	for containerIndex, container := range pod.Spec.Containers {
		if container.Name == fdbv1beta2.SidecarContainerName && container.Image != image {
			logger.Info(
				"Upgrading sidecar",
				"processGroupID",
				processGroup.ProcessGroupID,
				"oldImage",
				container.Image,
				"newImage",
				image,
			)
			err = r.PodLifecycleManager.UpdateImageVersion(
				logr.NewContext(ctx, logger),
				r,
				cluster,
				pod,
				containerIndex,
				image,
			)
			if err != nil {
				return false, err
			}

			return true, nil
		}
	}

	return false, nil
}
