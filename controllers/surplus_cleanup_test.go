/*
 * surplus_cleanup_test.go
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
	"slices"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient/mock"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbstatus"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("surplus cap cleanup during full reconciliation", func() {
	It("completes unexcluded manual removals with one surplus slot and no fault tolerance", func() {
		ctx := context.Background()
		cluster := internal.CreateDefaultCluster()
		cluster.Spec.DatabaseConfiguration.RedundancyMode = fdbv1beta2.RedundancyModeSingle
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
			fdbv1beta2.ProcessClassStorage: 1,
		}
		Expect(setupClusterForTest(cluster)).To(Succeed())
		Expect(cluster.DesiredFaultTolerance()).To(BeZero())
		adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
		Expect(err).NotTo(HaveOccurred())
		status, err := adminClient.GetStatus()
		Expect(err).NotTo(HaveOccurred())
		Expect(status.Client.DatabaseStatus.Healthy).To(BeTrue())
		coordinators := fdbstatus.GetCoordinatorsFromStatus(status)
		storage := cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)
		removedGroups := make([]*fdbv1beta2.ProcessGroupStatus, 0, 2)
		for _, group := range storage {
			if _, coordinator := coordinators[string(group.ProcessGroupID)]; coordinator {
				continue
			}
			Expect(group.IsMarkedForRemoval()).To(BeFalse())
			Expect(group.IsExcluded()).To(BeFalse())
			removedGroups = append(removedGroups, group)
			cluster.Spec.ProcessGroupsToRemove = append(
				cluster.Spec.ProcessGroupsToRemove,
				group.ProcessGroupID,
			)
			if len(removedGroups) == 2 {
				break
			}
		}
		Expect(removedGroups).To(HaveLen(2))
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())

		result, err := reconcileCluster(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeZero())
		_, err = reloadCluster(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(
			cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
		).To(HaveLen(len(storage)))
		for _, group := range removedGroups {
			Expect(
				fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, group.ProcessGroupID),
			).To(BeNil())
			key := client.ObjectKey{Namespace: cluster.Namespace, Name: group.GetPodName(cluster)}
			err = k8sClient.Get(ctx, key, &corev1.Pod{})
			Expect(k8serrors.IsNotFound(err)).To(BeTrue())
			key.Name = group.GetPvcName(cluster)
			err = k8sClient.Get(ctx, key, &corev1.PersistentVolumeClaim{})
			Expect(k8serrors.IsNotFound(err)).To(BeTrue())
		}
	})

	It(
		"retains excluded resources while degraded and restores capacity after status retirement",
		func() {
			ctx := context.Background()
			const desiredLogs = 4
			cluster := internal.CreateDefaultCluster()
			cluster.Spec.ProcessCounts.Log = desiredLogs
			cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
				fdbv1beta2.ProcessClassLog: 0,
			}
			Expect(setupClusterForTest(cluster)).To(Succeed())
			adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
			Expect(err).NotTo(HaveOccurred())
			status, err := adminClient.GetStatus()
			Expect(err).NotTo(HaveOccurred())
			coordinators := fdbstatus.GetCoordinatorsFromStatus(status)

			originalIDs := make([]fdbv1beta2.ProcessGroupID, 0, desiredLogs)
			var removedGroup *fdbv1beta2.ProcessGroupStatus
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog) {
				originalIDs = append(originalIDs, group.ProcessGroupID)
				if _, coordinator := coordinators[string(group.ProcessGroupID)]; !coordinator &&
					removedGroup == nil {
					removedGroup = group
				}
			}
			Expect(originalIDs).To(HaveLen(desiredLogs))
			Expect(removedGroup).NotTo(BeNil())
			removedID := removedGroup.ProcessGroupID
			// An unexcluded group may need replacement capacity before cleanup is safe; a zero cap does not bypass that check.
			removedGroup.MarkForRemoval()
			removedGroup.SetExclude()
			adminClient.ExcludedAddresses[removedGroup.GetExclusionString()] = fdbv1beta2.None{}
			Expect(k8sClient.Status().Update(ctx, cluster)).To(Succeed())

			assertLogResources := func(expected []fdbv1beta2.ProcessGroupID) {
				GinkgoHelper()
				options := internal.GetPodListOptions(cluster, fdbv1beta2.ProcessClassLog, "")
				pods := &corev1.PodList{}
				pvcs := &corev1.PersistentVolumeClaimList{}
				Expect(k8sClient.List(ctx, pods, options...)).To(Succeed())
				Expect(k8sClient.List(ctx, pvcs, options...)).To(Succeed())
				podIDs := make([]fdbv1beta2.ProcessGroupID, 0, len(pods.Items))
				pvcIDs := make([]fdbv1beta2.ProcessGroupID, 0, len(pvcs.Items))
				for _, pod := range pods.Items {
					podIDs = append(
						podIDs,
						internal.GetProcessGroupIDFromMeta(cluster, pod.ObjectMeta),
					)
				}
				for _, pvc := range pvcs.Items {
					pvcIDs = append(
						pvcIDs,
						internal.GetProcessGroupIDFromMeta(cluster, pvc.ObjectMeta),
					)
				}
				Expect(podIDs).To(ConsistOf(expected))
				Expect(pvcIDs).To(ConsistOf(expected))
			}
			reconcileOnce := func() {
				GinkgoHelper()
				result, err := reconcileObject(clusterReconciler, cluster.ObjectMeta, 0)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).NotTo(BeZero())
				_, err = reloadCluster(cluster)
				Expect(err).NotTo(HaveOccurred())
			}

			adminClient.TeamTracker = []fdbv1beta2.FoundationDBStatusTeamTracker{{
				Primary: true,
				State: fdbv1beta2.FoundationDBStatusDataState{
					Healthy:              false,
					MinReplicasRemaining: 1,
				},
			}}
			status, err = adminClient.GetStatus()
			Expect(err).NotTo(HaveOccurred())
			Expect(status.Client.DatabaseStatus.Available).To(BeTrue())

			By("preserving the deletion safeguard and the allocation cap across repeated retries")
			for range 3 {
				reconcileOnce()
				assertLogResources(originalIDs)
				Expect(
					cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog),
				).To(HaveLen(desiredLogs))
				group := fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, removedID)
				Expect(group).NotTo(BeNil())
				Expect(group.IsMarkedForRemoval()).To(BeTrue())
				Expect(group.IsExcluded()).To(BeTrue())
			}

			By(
				"reaching cleanup despite the full cap, and retiring the group before any replacement",
			)
			adminClient.TeamTracker = nil
			reconcileOnce()
			survivingIDs := slices.DeleteFunc(
				slices.Clone(originalIDs),
				func(id fdbv1beta2.ProcessGroupID) bool {
					return id == removedID
				},
			)
			assertLogResources(survivingIDs)
			Expect(
				cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog),
			).To(HaveLen(desiredLogs - 1))
			Expect(
				fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, removedID),
			).To(BeNil())

			By("restoring the desired count after status retirement releases capacity")
			result, err := reconcileCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())
			_, err = reloadCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			restoredIDs := make([]fdbv1beta2.ProcessGroupID, 0, desiredLogs)
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog) {
				restoredIDs = append(restoredIDs, group.ProcessGroupID)
			}
			Expect(restoredIDs).To(HaveLen(desiredLogs))
			Expect(restoredIDs).NotTo(ContainElement(removedID))
			assertLogResources(restoredIDs)
		},
	)
})
