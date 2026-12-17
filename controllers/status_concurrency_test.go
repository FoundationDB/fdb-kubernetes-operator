/*
 * status_concurrency_test.go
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
	"encoding/json"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

var _ = Describe("status optimistic concurrency", func() {
	ctx := context.Background()
	var statusClient client.Client
	var applyCalls int

	BeforeEach(func() {
		applyCalls = 0
		statusClient = interceptor.NewClient(k8sClient, interceptor.Funcs{
			SubResourceApply: func(
				ctx context.Context,
				kubeClient client.Client,
				subResource string,
				configuration runtime.ApplyConfiguration,
				opts ...client.SubResourceApplyOption,
			) error {
				applyCalls++
				// The fake status Apply drops the response; Patch retains it like the real client's Apply.
				applied := configuration.(runtime.Unstructured)
				response := &unstructured.Unstructured{Object: applied.UnstructuredContent()}
				data, err := json.Marshal(response)
				if err != nil {
					return err
				}
				applyOptions := (&client.SubResourceApplyOptions{}).ApplyOpts(opts)
				patchOptions := &client.SubResourcePatchOptions{}
				patchOptions.Raw = applyOptions.AsPatchOptions()
				if err := kubeClient.SubResource(subResource).
					Patch(ctx, response, client.RawPatch(types.ApplyPatchType, data), patchOptions); err != nil {
					return err
				}
				applied.SetUnstructuredContent(response.Object)
				return nil
			},
		})
	})

	DescribeTable(
		"preserves consecutive allocations and rejects a stale cluster status writer",
		func(limited bool) {
			cluster := internal.CreateDefaultCluster()
			if limited {
				cluster.Spec.AutomationOptions.MaxSurplusProcessGroups = map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit{
					fdbv1beta2.ProcessClassStorage: 2,
				}
			}
			Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
			cluster.SetGroupVersionKind(
				fdbv1beta2.SchemeGroupVersion.WithKind("FoundationDBCluster"),
			)
			reconciler := &FoundationDBClusterReconciler{
				Client:          statusClient,
				ServerSideApply: true,
			}
			stale := cluster.DeepCopy()

			for _, id := range []fdbv1beta2.ProcessGroupID{"storage-100", "storage-200"} {
				cluster.Status.ProcessGroups = append(cluster.Status.ProcessGroups,
					fdbv1beta2.NewProcessGroupStatus(id, fdbv1beta2.ProcessClassStorage, nil))
				Expect(reconciler.updateOrApply(ctx, cluster)).To(Succeed())
			}

			stale.Status.ProcessGroups = []*fdbv1beta2.ProcessGroupStatus{
				fdbv1beta2.NewProcessGroupStatus(
					"storage-300",
					fdbv1beta2.ProcessClassStorage,
					nil,
				),
			}
			Expect(k8serrors.IsConflict(reconciler.updateOrApply(ctx, stale))).To(BeTrue())
			Expect(applyCalls).To(Equal(3))

			current := &fdbv1beta2.FoundationDBCluster{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(cluster), current)).To(Succeed())
			Expect(current.Status.ProcessGroups).To(ConsistOf(
				HaveField("ProcessGroupID", fdbv1beta2.ProcessGroupID("storage-100")),
				HaveField("ProcessGroupID", fdbv1beta2.ProcessGroupID("storage-200")),
			))
		},
		Entry("without a surplus limit", false),
		Entry("with a surplus limit", true),
	)

	It("preserves consecutive backup status writes and rejects a stale writer", func() {
		backup := internal.CreateDefaultBackup(internal.CreateDefaultCluster())
		Expect(k8sClient.Create(ctx, backup)).To(Succeed())
		backup.SetGroupVersionKind(fdbv1beta2.SchemeGroupVersion.WithKind("FoundationDBBackup"))
		reconciler := &FoundationDBBackupReconciler{Client: statusClient, ServerSideApply: true}
		stale := backup.DeepCopy()

		for _, count := range []int{1, 2} {
			backup.Status.AgentCount = count
			Expect(reconciler.updateOrApply(ctx, backup)).To(Succeed())
		}
		stale.Status.AgentCount = 3
		Expect(k8serrors.IsConflict(reconciler.updateOrApply(ctx, stale))).To(BeTrue())
		_, err := reloadBackup(backup)
		Expect(err).NotTo(HaveOccurred())
		Expect(backup.Status.AgentCount).To(Equal(2))
	})

	It("preserves consecutive restore status writes and rejects a stale writer", func() {
		restore := createDefaultRestore(internal.CreateDefaultCluster())
		Expect(k8sClient.Create(ctx, restore)).To(Succeed())
		restore.SetGroupVersionKind(fdbv1beta2.SchemeGroupVersion.WithKind("FoundationDBRestore"))
		reconciler := &FoundationDBRestoreReconciler{Client: statusClient, ServerSideApply: true}
		stale := restore.DeepCopy()

		for _, state := range []fdbv1beta2.FoundationDBRestoreState{
			fdbv1beta2.QueuedFoundationDBRestoreState,
			fdbv1beta2.RunningFoundationDBRestoreState,
		} {
			restore.Status.State = state
			Expect(reconciler.updateOrApply(ctx, restore)).To(Succeed())
		}
		stale.Status.State = fdbv1beta2.AbortedFoundationDBRestoreState
		Expect(k8serrors.IsConflict(reconciler.updateOrApply(ctx, stale))).To(BeTrue())
		Expect(reloadRestore(restore)).To(Succeed())
		Expect(restore.Status.State).To(Equal(fdbv1beta2.RunningFoundationDBRestoreState))
	})
})
