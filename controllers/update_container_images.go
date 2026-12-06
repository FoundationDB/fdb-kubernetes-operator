/*
 * update_container_images.go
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
	"maps"
	"slices"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/podmanager"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type updateContainerImages struct{}

func (updateContainerImages) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	_ *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	// Still run cleanup if a previous rollout left pending annotations to clear after the policy was removed
	// or before an upgrade started.
	hasPending := slices.ContainsFunc(
		cluster.Status.ProcessGroups,
		func(group *fdbv1beta2.ProcessGroupStatus) bool {
			return group.GetConditionTime(fdbv1beta2.NeedsContainerImageUpdate) != nil
		},
	)
	if len(cluster.Spec.AutomationOptions.InPlaceImageUpdateContainers) == 0 && !hasPending {
		return nil
	}
	if cluster.IsBeingUpgraded() && !hasPending {
		return nil
	}

	manager, ok := r.PodLifecycleManager.(podmanager.PodLifecycleManagerWithContainerImageUpdates)
	if !ok {
		return &requeue{
			curError: fmt.Errorf(
				"pod lifecycle manager does not support in-place container image updates",
			),
		}
	}

	pods, err := r.PodLifecycleManager.GetPods(
		ctx,
		r,
		cluster,
		internal.GetPodListOptions(cluster, "", "")...)
	if err != nil {
		return &requeue{curError: err}
	}
	podsByProcessGroupID := make(map[fdbv1beta2.ProcessGroupID]*corev1.Pod, len(pods))
	for _, pod := range pods {
		podsByProcessGroupID[internal.GetProcessGroupIDFromMeta(cluster, pod.ObjectMeta)] = pod
	}

	defaultRequeue := &requeue{
		message:        "Waiting for auxiliary container images",
		delayedRequeue: true,
		delay:          5 * time.Second,
	}
	updateMarker := func(pod *corev1.Pod, marker string) error {
		return manager.UpdateContainerImages(ctx, r, cluster, pod, nil,
			pod.Annotations[fdbv1beta2.LastSpecKey], marker)
	}

	var candidate *containerImageUpdate
	var pendingPods int
	var actionTaken bool
	var serviceRequeue *requeue

	for _, group := range cluster.Status.ProcessGroups {
		if cluster.ProcessGroupIsBeingRemoved(group.ProcessGroupID) ||
			group.GetConditionTime(fdbv1beta2.ResourcesTerminating) != nil {
			continue
		}
		pod := podsByProcessGroupID[group.ProcessGroupID]
		if pod == nil || !pod.DeletionTimestamp.IsZero() {
			continue
		}
		pending, parseErr := internal.GetPendingImageUpdates(cluster, pod)
		if parseErr != nil {
			return &requeue{curError: parseErr}
		}
		suppressImageUpdateFailures(group, pod, pending)

		// Allow cancellation to clear deselected containers even if the Pod phase is not
		// Running or Pending (for example, Unknown or Failed) or the entire policy was removed.
		marker, err := internal.ImageUpdateAnnotation(pending)
		if err != nil {
			return &requeue{curError: err}
		}
		if pod.Annotations[fdbv1beta2.InPlaceImageUpdateAnnotation] != marker {
			if !actionTaken {
				if err = updateMarker(pod, marker); err != nil {
					return &requeue{curError: err}
				}
				group.UpdateCondition(fdbv1beta2.NeedsContainerImageUpdate, marker != "")
				actionTaken = true
			}
			if marker != "" {
				pendingPods++
			}
			continue
		}

		if pod.Status.Phase != corev1.PodRunning && pod.Status.Phase != corev1.PodPending {
			if len(pending) > 0 {
				pendingPods++
			}
			continue
		}

		desired, err := internal.GetPodSpec(cluster, group)
		if err != nil {
			return &requeue{curError: err}
		}
		images, err := internal.GetInPlaceImageUpdates(cluster, pod, desired)
		if err != nil {
			return &requeue{curError: err}
		}
		update := &containerImageUpdate{
			pod:     pod,
			group:   group,
			desired: desired,
			images:  images,
			pending: pending,
		}
		if len(pending) == 0 {
			if candidate == nil && len(images) > 0 &&
				canStartImageUpdate(group, pod, slices.Collect(maps.Keys(images))) {
				candidate = update
			}
			continue
		}

		// Allow corrections and rollbacks while a previous image cannot start.
		if len(images) > 0 {
			pendingPods++
			if !actionTaken {
				if req := ensureHeadlessServicePublishesNotReady(
					ctx,
					r,
					cluster,
					logger,
				); req != nil {
					serviceRequeue = req
					actionTaken = true
					continue
				}
				if err = update.apply(ctx, r, manager, cluster); err != nil {
					return &requeue{curError: err}
				}
				actionTaken = true
			}
			continue
		}

		if !internal.InPlaceImagesReady(pod, pending) {
			pendingPods++
			continue
		}
		if err = updateMarker(pod, ""); err != nil {
			return &requeue{curError: err}
		}
		group.UpdateCondition(fdbv1beta2.NeedsContainerImageUpdate, false)
	}

	if !actionTaken && pendingPods == 0 && candidate != nil && !cluster.IsBeingUpgraded() {
		if req := ensureHeadlessServicePublishesNotReady(ctx, r, cluster, logger); req != nil {
			serviceRequeue = req
			actionTaken = true
		} else {
			logger.Info(
				"Updating auxiliary container images in place",
				"pod",
				candidate.pod.Name,
				"images",
				candidate.images,
			)
			if err = candidate.apply(ctx, r, manager, cluster); err != nil {
				return &requeue{curError: err}
			}
			actionTaken = true
		}
	}

	// Status condition updates are kept in memory for subsequent subreconcilers in this pass
	// (such as replaceFailedProcessGroups) and persisted once by the final updateStatus subreconciler
	// to avoid back-to-back cluster status writes and optimistic-lock conflicts.
	if serviceRequeue != nil {
		return serviceRequeue
	}
	if actionTaken || pendingPods > 0 {
		return defaultRequeue
	}
	return nil
}

func ensureHeadlessServicePublishesNotReady(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	logger logr.Logger,
) *requeue {
	if internal.GetHeadlessService(cluster) == nil {
		return nil
	}
	service := &corev1.Service{}
	err := r.Get(ctx, client.ObjectKeyFromObject(cluster), service)
	if k8serrors.IsNotFound(err) {
		logger.Info(
			"Waiting for headless Service to be created before updating auxiliary container images",
			"service",
			cluster.Name,
		)
		return &requeue{
			message:        "Waiting for headless Service to publish not-ready addresses",
			delayedRequeue: true,
			delay:          5 * time.Second,
		}
	}
	if err != nil {
		return &requeue{curError: err}
	}
	if !service.Spec.PublishNotReadyAddresses {
		logger.Info(
			"Waiting for headless Service to publish not-ready addresses before updating auxiliary container images",
			"service",
			cluster.Name,
		)
		return &requeue{
			message:        "Waiting for headless Service to publish not-ready addresses",
			delayedRequeue: true,
			delay:          5 * time.Second,
		}
	}
	return nil
}

func canStartImageUpdate(
	group *fdbv1beta2.ProcessGroupStatus,
	pod *corev1.Pod,
	updating []string,
) bool {
	for _, condition := range group.ProcessGroupConditions {
		switch condition.ProcessGroupConditionType {
		case fdbv1beta2.IncorrectPodSpec,
			fdbv1beta2.IncorrectPodMetadata,
			fdbv1beta2.PodFailing,
			fdbv1beta2.PodPending,
			fdbv1beta2.ProcessHasHighRunLoopBusy:
		default:
			return false
		}
	}
	return internal.ContainersReadyExcept(pod, updating)
}

func suppressImageUpdateFailures(
	group *fdbv1beta2.ProcessGroupStatus,
	pod *corev1.Pod,
	pending map[string]internal.PendingImageUpdate,
) {
	if len(pending) > 0 &&
		(pod.Status.Phase == corev1.PodRunning || pod.Status.Phase == corev1.PodPending) &&
		internal.ContainersReadyExcept(pod, slices.Collect(maps.Keys(pending))) {
		group.UpdateCondition(fdbv1beta2.PodFailing, false)
		group.UpdateCondition(fdbv1beta2.PodPending, false)
	}
}

type containerImageUpdate struct {
	pod     *corev1.Pod
	group   *fdbv1beta2.ProcessGroupStatus
	desired *corev1.PodSpec
	images  map[string]string
	pending map[string]internal.PendingImageUpdate
}

func (update *containerImageUpdate) apply(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	manager podmanager.PodLifecycleManagerWithContainerImageUpdates,
	cluster *fdbv1beta2.FoundationDBCluster,
) error {
	internal.RecordImageUpdates(update.pod, update.images, update.pending)
	hash, err := internal.GetPodSpecHash(cluster, update.group, update.desired)
	if err != nil {
		return err
	}
	marker, err := internal.ImageUpdateAnnotation(update.pending)
	if err != nil {
		return err
	}
	if err = manager.UpdateContainerImages(
		ctx,
		r,
		cluster,
		update.pod,
		update.images,
		hash,
		marker,
	); err != nil {
		return err
	}
	update.group.UpdateCondition(fdbv1beta2.NeedsContainerImageUpdate, marker != "")
	suppressImageUpdateFailures(update.group, update.pod, update.pending)
	return nil
}
