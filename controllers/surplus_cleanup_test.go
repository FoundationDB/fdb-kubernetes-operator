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
	"time"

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
	It(
		"rolls out transaction system Pods in batches while waiting for successor readiness",
		func() {
			ctx := context.Background()
			classes := []fdbv1beta2.ProcessClass{
				fdbv1beta2.ProcessClassLog,
				fdbv1beta2.ProcessClassStateless,
			}
			cluster := internal.CreateDefaultCluster()
			cluster.Spec.AutomationOptions.PodUpdateStrategy = fdbv1beta2.PodUpdateStrategyTransactionReplacement
			cluster.Spec.AutomationOptions.Replacements.FailureDetectionTimeSeconds = new(600)
			cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
				fdbv1beta2.ProcessClassLog:       1,
				fdbv1beta2.ProcessClassStateless: 1,
			}
			Expect(setupClusterForTest(cluster)).To(Succeed())
			adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
			Expect(err).NotTo(HaveOccurred())
			originalGroups := make(map[fdbv1beta2.ProcessClass][]*fdbv1beta2.ProcessGroupStatus)
			for _, processClass := range classes {
				originalGroups[processClass] = cluster.Status.ProcessGroupsByProcessClass(
					processClass,
				)
				Expect(len(originalGroups[processClass])).To(BeNumerically(">", 1))
				cluster.Spec.Processes[processClass] = fdbv1beta2.ProcessSettings{
					PodTemplate: &corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							NodeSelector: map[string]string{"placement": "updated"},
						},
					},
				}
			}
			Expect(k8sClient.Update(ctx, cluster)).To(Succeed())

			reconcileOnce := func() bool {
				GinkgoHelper()
				result, err := reconcileObject(clusterReconciler, cluster.ObjectMeta, 0)
				Expect(err).NotTo(HaveOccurred())
				_, err = reloadCluster(cluster)
				Expect(err).NotTo(HaveOccurred())
				for _, processClass := range classes {
					groups := cluster.Status.ProcessGroupsByProcessClass(processClass)
					Expect(len(groups)).To(BeNumerically("<=", len(originalGroups[processClass])+1))
				}
				return result.RequeueAfter == 0
			}

			By(
				"waiting for the first successor instead of excluding either transaction class early",
			)
			clusterReconciler.SimulationOptions.SimulateTime = false
			Expect(reconcileOnce()).To(BeFalse())
			Expect(adminClient.ExcludedAddresses).To(BeEmpty())
			var successorID fdbv1beta2.ProcessGroupID
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog) {
				if fdbv1beta2.FindProcessGroupByID(
					originalGroups[fdbv1beta2.ProcessClassLog],
					group.ProcessGroupID,
				) == nil {
					successorID = group.ProcessGroupID
				}
			}
			Expect(successorID).NotTo(BeEmpty())
			adminClient.MockMissingProcessGroup(successorID, true)
			for range 2 {
				Expect(reconcileOnce()).To(BeFalse())
				Expect(adminClient.ExcludedAddresses).To(BeEmpty())
				for _, processClass := range classes {
					groups := cluster.Status.ProcessGroupsByProcessClass(processClass)
					Expect(groups).To(HaveLen(len(originalGroups[processClass]) + 1))
					for _, original := range originalGroups[processClass] {
						group := fdbv1beta2.FindProcessGroupByID(groups, original.ProcessGroupID)
						Expect(group).NotTo(BeNil())
						Expect(group.IsExcluded()).To(BeFalse())
					}
				}
			}
			Expect(
				fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, successorID).
					GetConditionTime(fdbv1beta2.MissingProcesses),
			).NotTo(BeNil())
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStateless) {
				Expect(group.GetConditionTime(fdbv1beta2.MissingProcesses)).To(BeNil())
			}

			By(
				"reusing the surplus slot until every Pod has the new spec and all predecessors retire",
			)
			adminClient.MockMissingProcessGroup(successorID, false)
			Expect(reconcileOnce()).To(BeFalse())
			Expect(adminClient.ExcludedAddresses).NotTo(BeEmpty())
			// Readiness has released exclusion; skip the mock's unrelated Pod-uptime waits for the remaining batches.
			clusterReconciler.SimulationOptions.SimulateTime = true
			var completed bool
			for range 50 {
				if reconcileOnce() {
					completed = true
					break
				}
			}
			Expect(completed).To(BeTrue())
			for _, processClass := range classes {
				groups := cluster.Status.ProcessGroupsByProcessClass(processClass)
				Expect(groups).To(HaveLen(len(originalGroups[processClass])))
				pods := &corev1.PodList{}
				Expect(
					k8sClient.List(
						ctx,
						pods,
						internal.GetPodListOptions(cluster, processClass, "")...),
				).To(Succeed())
				Expect(pods.Items).To(HaveLen(len(groups)))
				for _, pod := range pods.Items {
					Expect(pod.Spec.NodeSelector).To(HaveKeyWithValue("placement", "updated"))
				}
				for _, original := range originalGroups[processClass] {
					Expect(
						fdbv1beta2.FindProcessGroupByID(groups, original.ProcessGroupID),
					).To(BeNil())
					key := client.ObjectKey{
						Namespace: cluster.Namespace,
						Name:      original.GetPodName(cluster),
					}
					Expect(
						k8serrors.IsNotFound(k8sClient.Get(ctx, key, &corev1.Pod{})),
					).To(BeTrue())
					if processClass.IsStateful() {
						key.Name = original.GetPvcName(cluster)
						Expect(
							k8serrors.IsNotFound(
								k8sClient.Get(ctx, key, &corev1.PersistentVolumeClaim{}),
							),
						).To(BeTrue())
					}
				}
			}
		},
	)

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

	DescribeTable(
		"retains failed manual removals within the cap while waiting for replication",
		func(increaseAllowance bool) {
			ctx := context.Background()
			const desiredStorage = 4
			cluster := internal.CreateDefaultCluster()
			cluster.Spec.ProcessCounts.Storage = desiredStorage
			cluster.Spec.DatabaseConfiguration.RedundancyMode = fdbv1beta2.RedundancyModeDouble
			cluster.Spec.AutomationOptions.Replacements.Enabled = new(false)
			cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
				fdbv1beta2.ProcessClassStorage: 0,
			}
			Expect(setupClusterForTest(cluster)).To(Succeed())
			Expect(cluster.DesiredFaultTolerance()).To(Equal(1))
			adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
			Expect(err).NotTo(HaveOccurred())
			status, err := adminClient.GetStatus()
			Expect(err).NotTo(HaveOccurred())
			coordinators := fdbstatus.GetCoordinatorsFromStatus(status)

			originalIDs := make([]fdbv1beta2.ProcessGroupID, 0, desiredStorage)
			var removedGroup *fdbv1beta2.ProcessGroupStatus
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage) {
				originalIDs = append(originalIDs, group.ProcessGroupID)
				if _, coordinator := coordinators[string(group.ProcessGroupID)]; !coordinator &&
					removedGroup == nil {
					removedGroup = group
				}
			}
			Expect(originalIDs).To(HaveLen(desiredStorage))
			Expect(removedGroup).NotTo(BeNil())
			removedID := removedGroup.ProcessGroupID
			Expect(removedGroup.IsExcluded()).To(BeFalse())
			cluster.Spec.ProcessGroupsToRemove = []fdbv1beta2.ProcessGroupID{removedID}
			Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
			removedGroup = fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, removedID)
			removedGroup.UpdateCondition(fdbv1beta2.MissingProcesses, true)
			removedGroup.UpdateConditionTime(
				fdbv1beta2.MissingProcesses,
				time.Now().Add(-10*time.Minute).Unix(),
			)
			Expect(k8sClient.Status().Update(ctx, cluster)).To(Succeed())
			adminClient.MockMissingProcessGroup(removedID, true)
			clusterReconciler.SimulationOptions.SimulateTime = false

			assertStorageResources := func(expected []fdbv1beta2.ProcessGroupID) {
				GinkgoHelper()
				options := internal.GetPodListOptions(cluster, fdbv1beta2.ProcessClassStorage, "")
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
			Expect(
				fdbstatus.HasDesiredFaultToleranceFromStatus(testLogger, status, cluster),
			).To(BeFalse())

			By("preserving the deletion safeguard and the allocation cap across repeated retries")
			for range 3 {
				reconcileOnce()
				assertStorageResources(originalIDs)
				Expect(
					cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
				).To(HaveLen(desiredStorage))
				group := fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, removedID)
				Expect(group).NotTo(BeNil())
				Expect(group.IsMarkedForRemoval()).To(BeTrue())
				Expect(group.IsExcluded()).To(BeTrue())
			}

			allocatedIDs := originalIDs
			if increaseAllowance {
				By("allocating one successor only after an explicit allowance increase")
				cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 1
				Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
				reconcileOnce()
				allocatedIDs = make([]fdbv1beta2.ProcessGroupID, 0, desiredStorage+1)
				for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage) {
					allocatedIDs = append(allocatedIDs, group.ProcessGroupID)
				}
				Expect(allocatedIDs).To(HaveLen(desiredStorage + 1))
				Expect(allocatedIDs).To(ContainElements(originalIDs))
				for range 2 {
					reconcileOnce()
					assertStorageResources(allocatedIDs)
					Expect(
						cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
					).To(HaveLen(desiredStorage + 1))
				}
			}

			By(
				"reaching cleanup at the full cap once replication permits status retirement",
			)
			// Allocating a successor does not simulate FoundationDB restoring replication.
			adminClient.TeamTracker = nil
			reconcileOnce()
			survivingIDs := slices.DeleteFunc(
				slices.Clone(allocatedIDs),
				func(id fdbv1beta2.ProcessGroupID) bool {
					return id == removedID
				},
			)
			assertStorageResources(survivingIDs)
			Expect(
				cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
			).To(HaveLen(len(allocatedIDs) - 1))
			Expect(
				fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, removedID),
			).To(BeNil())

			By("restoring the desired count after status retirement releases capacity")
			// Retirement completed with missing-process checks enabled; skip unrelated mock Pod-uptime waits.
			clusterReconciler.SimulationOptions.SimulateTime = true
			result, err := reconcileCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())
			_, err = reloadCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			restoredIDs := make([]fdbv1beta2.ProcessGroupID, 0, desiredStorage)
			for _, group := range cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage) {
				restoredIDs = append(restoredIDs, group.ProcessGroupID)
			}
			Expect(restoredIDs).To(HaveLen(desiredStorage))
			Expect(restoredIDs).NotTo(ContainElement(removedID))
			assertStorageResources(restoredIDs)
		},
		Entry("when replication recovers without raising the cap", false),
		Entry("when an operator raises the cap before replication recovers", true),
	)
})
