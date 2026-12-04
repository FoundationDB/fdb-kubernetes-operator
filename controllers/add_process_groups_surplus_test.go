/*
 * add_process_groups_surplus_test.go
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
	"math"
	"slices"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("process group surplus allocation", func() {
	var cluster *fdbv1beta2.FoundationDBCluster
	var desiredStorage int
	ctx := context.Background()

	BeforeEach(func() {
		cluster = internal.CreateDefaultCluster()
		Expect(setupClusterForTest(cluster)).To(Succeed())
		desiredStorage = len(
			cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
		)
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
			fdbv1beta2.ProcessClassStorage: 0,
		}
	})

	persist := func() {
		GinkgoHelper()
		status := cluster.Status
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
		cluster.Status = status
		Expect(clusterReconciler.updateOrApply(ctx, cluster)).To(Succeed())
	}
	allocate := func() *requeue {
		return addProcessGroups{}.reconcile(
			ctx,
			clusterReconciler,
			cluster,
			nil,
			globalControllerLogger,
		)
	}
	firstActive := func(processClass fdbv1beta2.ProcessClass) *fdbv1beta2.ProcessGroupStatus {
		GinkgoHelper()
		for _, group := range cluster.Status.ProcessGroupsByProcessClass(processClass) {
			if !group.IsMarkedForRemoval() {
				return group
			}
		}
		Fail("no active process group found")
		return nil
	}
	assertBlocked := func(result *requeue) {
		GinkgoHelper()
		Expect(result).NotTo(BeNil())
		Expect(result.curError).NotTo(HaveOccurred())
		Expect(result.delayedRequeue).To(BeTrue())
	}

	It("counts successive attempts until status retirement, even after physical cleanup", func() {
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 2
		original := firstActive(fdbv1beta2.ProcessClassStorage)
		group := original
		for generation := range 2 {
			group.MarkForRemoval()
			if generation == 0 {
				group.SetExclude()
			} else {
				group.ExclusionSkipped = true
			}
			persist()
			Expect(allocate()).To(BeNil())
			group = cluster.Status.ProcessGroups[len(cluster.Status.ProcessGroups)-1]
			Expect(group.ProcessClass).To(Equal(fdbv1beta2.ProcessClassStorage))
			// No Pod or PVC is created: the new status entry reserves its allocation immediately.
		}
		group.MarkForRemoval()
		persist()
		assertBlocked(allocate())
		Expect(cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)).
			To(HaveLen(desiredStorage + 2))

		By("also blocking allocations when a lowered cap is already exceeded")
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 1
		persist()
		before := cluster.Status.DeepCopy()
		assertBlocked(allocate())
		Expect(cluster.Status).To(Equal(*before))
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 2
		persist()

		By("retaining capacity after physical cleanup")
		pod, err := internal.GetPod(cluster, original)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Delete(ctx, pod)).To(Succeed())
		pvc, err := internal.GetPvc(cluster, original)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Delete(ctx, pvc)).To(Succeed())
		assertBlocked(allocate())
		Expect(cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)).
			To(HaveLen(desiredStorage + 2))

		By("releasing capacity when the group leaves status")
		cluster.Status.ProcessGroups = slices.DeleteFunc(cluster.Status.ProcessGroups,
			func(candidate *fdbv1beta2.ProcessGroupStatus) bool {
				return candidate.ProcessGroupID == original.ProcessGroupID
			})
		persist()
		Expect(allocate()).To(BeNil())
		Expect(cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)).
			To(HaveLen(desiredStorage + 2))
		Expect(
			fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, original.ProcessGroupID),
		).To(BeNil())
	})

	It("partially fills a deficit when only one surplus allocation is available", func() {
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 1
		firstActive(fdbv1beta2.ProcessClassStorage).MarkForRemoval()
		firstActive(fdbv1beta2.ProcessClassStorage).MarkForRemoval()
		persist()
		assertBlocked(allocate())
		Expect(
			cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
		).To(HaveLen(desiredStorage + 1))
		assertBlocked(allocate())
		Expect(
			cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
		).To(HaveLen(desiredStorage + 1))
	})

	It("keeps classes independent and leaves omitted classes unlimited", func() {
		firstActive(fdbv1beta2.ProcessClassStorage).MarkForRemoval()
		firstActive(fdbv1beta2.ProcessClassLog).MarkForRemoval()
		persist()
		before := len(cluster.Status.ProcessGroups)
		assertBlocked(allocate())
		Expect(cluster.Status.ProcessGroups).To(HaveLen(before + 1))
		Expect(
			cluster.Status.ProcessGroups[len(cluster.Status.ProcessGroups)-1].ProcessClass,
		).To(Equal(fdbv1beta2.ProcessClassLog))
		Expect(
			cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
		).To(HaveLen(desiredStorage))
	})

	DescribeTable("fills unused desired capacity without overflowing the allowance",
		func(allowance fdbv1beta2.ProcessGroupSurplusLimit) {
			cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = allowance
			cluster.Spec.ProcessCounts.Storage++
			persist()
			Expect(allocate()).To(BeNil())
			Expect(
				cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage),
			).To(HaveLen(desiredStorage + 1))
		},
		Entry("zero allowance", fdbv1beta2.ProcessGroupSurplusLimit(0)),
		Entry("largest allowance", fdbv1beta2.ProcessGroupSurplusLimit(math.MaxInt)),
	)
})
