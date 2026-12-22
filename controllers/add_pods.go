/*
 * add_pods.go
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

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/errors"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
)

// addPods provides a reconciliation step for adding new pods to a cluster.
type addPods struct{}

// reconcile runs the reconciler's work.
func (a addPods) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	_ *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	configMap, err := internal.GetConfigMap(cluster)
	if err != nil {
		return &requeue{curError: err}
	}
	existingConfigMap := &corev1.ConfigMap{}
	err = r.Get(
		ctx,
		types.NamespacedName{Namespace: configMap.Namespace, Name: configMap.Name},
		existingConfigMap,
	)
	if err != nil && k8serrors.IsNotFound(err) {
		logger.Info("Creating config map", "name", configMap.Name)
		err = r.Create(ctx, configMap)
		if err != nil {
			return &requeue{curError: err}
		}
	} else if err != nil {
		return &requeue{curError: err}
	}

	// The replacement can precede the retiring pod in status. Update all labels
	// before creating any pods so spread constraints can count the survivors.
	labelRetiringPods := r.EnableRetiringPodLabel &&
		cluster.ShouldIncludePodTemplateGenerationLabel()
	var missing []*fdbv1beta2.ProcessGroupStatus
	blocked := make(map[fdbv1beta2.ProcessClass]bool)
	var labelErr error
	for _, processGroup := range cluster.Status.ProcessGroups {
		pod, err := r.PodLifecycleManager.GetPod(ctx, r, cluster, processGroup.GetPodName(cluster))
		if k8serrors.IsNotFound(err) {
			missing = append(missing, processGroup)
			continue
		}
		if err != nil {
			return &requeue{curError: err}
		}
		if labelRetiringPods && processGroup.IsMarkedForRemoval() &&
			pod.Labels[fdbv1beta2.PodTemplateGenerationLabel] != fdbv1beta2.PodTemplateGenerationRemovalValue {
			if pod.Labels == nil {
				pod.Labels = make(map[string]string)
			}
			pod.Labels[fdbv1beta2.PodTemplateGenerationLabel] = fdbv1beta2.PodTemplateGenerationRemovalValue
			if err := r.PodLifecycleManager.UpdateMetadata(ctx, r, cluster, pod); err != nil {
				// A failed update for one class must not prevent other classes from recovering.
				logger.Error(err, "Could not label retiring pod", "pod", pod.Name,
					"processGroupID", processGroup.ProcessGroupID)
				blocked[processGroup.ProcessClass] = true
				labelErr = fmt.Errorf("labeling retiring pod %s: %w", pod.Name, err)
			}
		}
	}

	for _, processGroup := range missing {
		if blocked[processGroup.ProcessClass] {
			continue
		}
		// If this process group is marked for removal, we normally don't want to spin it back up
		// again. However, in a downscaling scenario, it could be that this is a storage node that
		// is still draining its data onto another one. Therefore, we only want to leave it off
		// (by continuing) if the cluster says that this process group is fully drained and safe
		// to delete, which is the case if a previous run of the `removeProcessGroups` subreconciler
		// has marked it as excluded in the cluster status (it does so only after executing the
		// `exclude` FDB command and being told that the nodes in question are fully excluded).
		if processGroup.IsMarkedForRemoval() && processGroup.IsExcluded() {
			continue
		}

		pod, err := internal.GetPod(cluster, processGroup)
		if err != nil {
			r.Recorder.Event(
				cluster,
				corev1.EventTypeWarning,
				"GetPod",
				fmt.Sprintf(
					"failed to get the PodSpec for %s with error: %s",
					processGroup.ProcessGroupID,
					err,
				),
			)
			return &requeue{curError: err}
		}

		serverPerPod, err := internal.GetServersPerPodForPod(pod, processGroup.ProcessClass)
		if err != nil {
			return &requeue{curError: err}
		}

		configMapHash, err := internal.GetDynamicConfHash(
			configMap,
			processGroup.ProcessClass,
			internal.GetImageType(pod),
			serverPerPod,
		)
		if err != nil {
			return &requeue{curError: err}
		}

		pod.Annotations[fdbv1beta2.LastConfigMapKey] = configMapHash

		if cluster.GetPublicIPSource() == fdbv1beta2.PublicIPSourceService {
			service := &corev1.Service{}
			err = r.Get(
				ctx,
				types.NamespacedName{Namespace: pod.Namespace, Name: pod.Name},
				service,
			)
			if err != nil {
				return &requeue{curError: err}
			}
			ip := service.Spec.ClusterIP
			if ip == "" {
				logger.Info(
					"Service does not have an IP address",
					"processGroupID",
					processGroup.ProcessGroupID,
				)
				return &requeue{
					message: fmt.Sprintf("Service %s does not have an IP address", service.Name),
				}
			}
			pod.Annotations[fdbv1beta2.PublicIPAnnotation] = ip
		}

		err = r.PodLifecycleManager.CreatePod(logr.NewContext(ctx, logger), r, pod)
		if err != nil {
			if errors.IsQuotaExceeded(err) {
				return &requeue{curError: err, delayedRequeue: true}
			}

			return &requeue{curError: err, delayedRequeue: true}
		}
	}

	if labelErr != nil {
		return &requeue{curError: labelErr}
	}
	return nil
}
