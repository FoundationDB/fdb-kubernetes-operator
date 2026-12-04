/*
 * replacement_admission_test.go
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

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("replacement surplus admission", func() {
	var cluster *fdbv1beta2.FoundationDBCluster
	var storage []*fdbv1beta2.ProcessGroupStatus
	ctx := context.Background()

	BeforeEach(func() {
		cluster = internal.CreateDefaultCluster()
		Expect(setupClusterForTest(cluster)).To(Succeed())
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
			fdbv1beta2.ProcessClassStorage: 0,
		}
		cluster.Spec.AutomationOptions.MaxConcurrentReplacements = new(10)
		cluster.Spec.AutomationOptions.Replacements.MaxConcurrentReplacements = new(10)
		cluster.Spec.AutomationOptions.Replacements.FailureDetectionTimeSeconds = new(600)
		cluster.Spec.AutomationOptions.Replacements.FaultDomainBasedReplacements = new(false)
		storage = cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)
		Expect(storage).To(HaveLen(4))
	})

	persist := func() {
		GinkgoHelper()
		status := cluster.Status
		Expect(k8sClient.Update(ctx, cluster)).To(Succeed())
		cluster.Status = status
		Expect(clusterReconciler.updateOrApply(ctx, cluster)).To(Succeed())
	}
	prepare := func(group *fdbv1beta2.ProcessGroupStatus, automatic bool) {
		GinkgoHelper()
		group = fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, group.ProcessGroupID)
		Expect(group).NotTo(BeNil())
		if automatic {
			group.UpdateCondition(fdbv1beta2.MissingProcesses, true)
			group.UpdateConditionTime(
				fdbv1beta2.MissingProcesses,
				time.Now().Add(-time.Hour).Unix(),
			)
			return
		}
		pod := &corev1.Pod{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{
			Namespace: cluster.Namespace, Name: group.GetPodName(cluster),
		}, pod)).To(Succeed())
		pod.Spec.NodeSelector = map[string]string{"previous-placement": "true"}
		pod.Annotations[fdbv1beta2.LastSpecKey] = "previous-spec"
		Expect(k8sClient.Update(ctx, pod)).To(Succeed())
	}
	run := func(automatic bool) *requeue {
		GinkgoHelper()
		persist()
		if automatic {
			return replaceFailedProcessGroups{}.reconcile(
				ctx,
				clusterReconciler,
				cluster,
				nil,
				testLogger,
			)
		}
		return replaceMisconfiguredProcessGroups{}.reconcile(
			ctx,
			clusterReconciler,
			cluster,
			nil,
			testLogger,
		)
	}
	allocate := func() {
		GinkgoHelper()
		persist()
		Expect(
			addProcessGroups{}.reconcile(ctx, clusterReconciler, cluster, nil, testLogger),
		).To(BeNil())
	}
	assertBlocked := func(result *requeue) {
		GinkgoHelper()
		Expect(result).NotTo(BeNil())
		Expect(result.curError).NotTo(HaveOccurred())
		Expect(
			result.delayedRequeue,
		).To(BeTrue(), "capacity waits must allow later cleanup reconcilers to run")
		Expect(result.delay).To(Equal(surplusRequeueDelay))
	}

	DescribeTable("marks only replacements with room for their successors",
		func(automatic bool, surplus, admitted int) {
			cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] =
				fdbv1beta2.ProcessGroupSurplusLimit(surplus)
			prepare(storage[0], automatic)
			prepare(storage[1], automatic)
			before := len(cluster.Status.ProcessGroups)
			result := run(automatic)
			if admitted == 0 {
				assertBlocked(result)
			} else if result != nil {
				Expect(result.curError).NotTo(HaveOccurred())
			}
			Expect(getRemovedProcessGroupIDs(cluster)).To(HaveLen(admitted))
			Expect(cluster.Status.ProcessGroups).To(HaveLen(before))
			allocate()
			Expect(cluster.Status.ProcessGroups).To(HaveLen(before + admitted))
		},
		Entry("planned replacements at the cap", false, 0, 0),
		Entry("automatic replacements at the cap", true, 0, 0),
		Entry("one successor available for planned replacements", false, 1, 1),
		Entry("one successor available for automatic replacements", true, 1, 1),
	)

	DescribeTable("reserves capacity for an existing desired-count deficit",
		func(automatic bool) {
			cluster.Spec.ProcessCounts.Storage++
			prepare(storage[0], automatic)
			before := len(cluster.Status.ProcessGroups)
			assertBlocked(run(automatic))
			Expect(getRemovedProcessGroupIDs(cluster)).To(BeEmpty())
			allocate()
			Expect(cluster.Status.ProcessGroups).To(HaveLen(before + 1))
		},
		Entry("planned replacement", false),
		Entry("automatic replacement", true),
	)

	DescribeTable("retires excess groups above the cap without reserving successors",
		func(automatic bool) {
			cluster.Spec.ProcessCounts.Storage--
			prepare(storage[0], automatic)
			prepare(storage[1], automatic)
			before := len(cluster.Status.ProcessGroups)
			result := run(automatic)
			if result != nil {
				Expect(result.curError).NotTo(HaveOccurred())
			}
			Expect(getRemovedProcessGroupIDs(cluster)).To(HaveLen(1))
			allocate()
			Expect(cluster.Status.ProcessGroups).To(HaveLen(before))
			assertBlocked(run(automatic))
			Expect(getRemovedProcessGroupIDs(cluster)).To(HaveLen(1))
		},
		Entry("planned replacement", false),
		Entry("automatic replacement", true),
	)

	It("reserves a planned successor before the automatic replacement step", func() {
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[fdbv1beta2.ProcessClassStorage] = 1
		plannedID := storage[0].ProcessGroupID
		prepare(storage[0], false)
		prepare(storage[1], true)
		before := len(cluster.Status.ProcessGroups)
		result := run(false)
		if result != nil {
			Expect(result.curError).NotTo(HaveOccurred())
		}
		_, err := reloadCluster(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(getRemovedProcessGroupIDs(cluster)).To(ConsistOf(plannedID))
		assertBlocked(run(true))
		Expect(getRemovedProcessGroupIDs(cluster)).To(ConsistOf(plannedID))
		Expect(cluster.Status.ProcessGroups).To(HaveLen(before))
		allocate()
		Expect(cluster.Status.ProcessGroups).To(HaveLen(before + 1))

		By("continuing to count the predecessor after exclusion releases its concurrency slot")
		predecessor := fdbv1beta2.FindProcessGroupByID(cluster.Status.ProcessGroups, plannedID)
		Expect(predecessor).NotTo(BeNil())
		predecessor.SetExclude()
		assertBlocked(run(true))
		Expect(getRemovedProcessGroupIDs(cluster)).To(ConsistOf(plannedID))
	})

	DescribeTable("does not spend the concurrency budget on a class blocked by its cap",
		func(automatic bool) {
			logGroup := cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassLog)[0]
			groups := []*fdbv1beta2.ProcessGroupStatus{storage[0], logGroup}
			for _, group := range cluster.Status.ProcessGroups {
				if group != storage[0] && group != logGroup {
					groups = append(groups, group)
				}
			}
			cluster.Status.ProcessGroups = groups
			cluster.Spec.AutomationOptions.MaxConcurrentReplacements = new(1)
			cluster.Spec.AutomationOptions.Replacements.MaxConcurrentReplacements = new(1)
			prepare(storage[0], automatic)
			prepare(logGroup, automatic)
			result := run(automatic)
			if result != nil {
				Expect(result.curError).NotTo(HaveOccurred())
			}
			Expect(getRemovedProcessGroupIDs(cluster)).To(ConsistOf(logGroup.ProcessGroupID))
		},
		Entry("planned replacements", false),
		Entry("automatic replacements", true),
	)
})
