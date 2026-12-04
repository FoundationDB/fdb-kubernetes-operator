/*
 * process_group_reservations_test.go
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

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("process group allocation reservations", func() {
	It("preserves consecutive allocations and rejects a stale status writer", func() {
		ctx := context.Background()
		cluster := internal.CreateDefaultCluster()
		cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
			fdbv1beta2.ProcessClassStorage: 2,
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		reconciler := NewFoundationDBClusterReconciler(clusterReconciler.PodLifecycleManager)
		reconciler.Client = k8sClient
		reconciler.ServerSideApply = true
		stale := cluster.DeepCopy()

		for _, id := range []fdbv1beta2.ProcessGroupID{"storage-100", "storage-200"} {
			cluster.Status.ProcessGroups = append(cluster.Status.ProcessGroups,
				fdbv1beta2.NewProcessGroupStatus(id, fdbv1beta2.ProcessClassStorage, nil))
			Expect(reconciler.updateOrApply(ctx, cluster)).To(Succeed())
		}

		stale.Status.ProcessGroups = []*fdbv1beta2.ProcessGroupStatus{
			fdbv1beta2.NewProcessGroupStatus("storage-300", fdbv1beta2.ProcessClassStorage, nil),
		}
		Expect(k8serrors.IsConflict(reconciler.updateOrApply(ctx, stale))).To(BeTrue())

		current := &fdbv1beta2.FoundationDBCluster{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(cluster), current)).To(Succeed())
		Expect(current.Status.ProcessGroups).To(ConsistOf(
			HaveField("ProcessGroupID", fdbv1beta2.ProcessGroupID("storage-100")),
			HaveField("ProcessGroupID", fdbv1beta2.ProcessGroupID("storage-200")),
		))
	})
})
