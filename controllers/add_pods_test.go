/*
 * add_pods_test.go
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
	"sort"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

var _ = Describe("add_pods", func() {
	var cluster *fdbv1beta2.FoundationDBCluster
	var err error
	var requeue *requeue
	var initialPods *corev1.PodList
	var newPods *corev1.PodList
	var processGroupWithoutPod *fdbv1beta2.ProcessGroupStatus

	BeforeEach(func() {
		cluster = internal.CreateDefaultCluster()
		err = internal.NormalizeClusterSpec(cluster, internal.DeprecationOptions{})
		Expect(err).NotTo(HaveOccurred())

		err = k8sClient.Create(context.TODO(), cluster)
		Expect(err).NotTo(HaveOccurred())

		result, err := reconcileCluster(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeZero())

		generation, err := reloadCluster(cluster)
		Expect(err).NotTo(HaveOccurred())
		Expect(generation).To(Equal(int64(1)))

		initialPods = &corev1.PodList{}
		err = k8sClient.List(context.TODO(), initialPods)
		Expect(err).NotTo(HaveOccurred())
	})

	JustBeforeEach(func() {
		requeue = addPods{}.reconcile(
			context.TODO(),
			clusterReconciler,
			cluster,
			nil,
			globalControllerLogger,
		)
		Expect(err).NotTo(HaveOccurred())
		_, err = reloadCluster(cluster)
		Expect(err).NotTo(HaveOccurred())

		newPods = &corev1.PodList{}
		err = k8sClient.List(context.TODO(), newPods)
		Expect(err).NotTo(HaveOccurred())
		sort.Slice(newPods.Items, func(i1, i2 int) bool {
			return newPods.Items[i1].Name < newPods.Items[i2].Name
		})
	})

	Context("with a reconciled cluster", func() {
		It("should not requeue", func() {
			Expect(requeue).To(BeNil())
		})

		It("should not create any pods", func() {
			Expect(newPods.Items).To(HaveLen(len(initialPods.Items)))
		})
	})

	Context("with a storage process group with no pod defined", func() {
		var newProcessGroupID fdbv1beta2.ProcessGroupID

		BeforeEach(func() {
			for i := 1; i < 100; i++ {
				_, processGroupID := cluster.GetProcessGroupID(fdbv1beta2.ProcessClassStorage, i)
				processGroup := fdbv1beta2.FindProcessGroupByID(
					cluster.Status.ProcessGroups,
					processGroupID,
				)
				// If that process group ID is already in use pick another one.
				if processGroup != nil {
					continue
				}

				processGroupWithoutPod = fdbv1beta2.NewProcessGroupStatus(
					processGroupID,
					fdbv1beta2.ProcessClassStorage,
					[]string{"100.101.102.103"},
				)
				newProcessGroupID = processGroupID
			}

			cluster.Status.ProcessGroups = append(
				cluster.Status.ProcessGroups,
				processGroupWithoutPod,
			)
		})

		It("should not requeue", func() {
			Expect(requeue).To(BeNil())
		})

		It("should create an extra pod", func() {
			expectNewPodToHaveBeenCreated(initialPods, newPods, cluster, newProcessGroupID)
		})

		When("a replacement comes before the retiring pod in status", func() {
			var retiring *fdbv1beta2.ProcessGroupStatus
			var hash string

			BeforeEach(func() {
				clusterReconciler.EnableRetiringPodLabel = true
				DeferCleanup(func() { clusterReconciler.EnableRetiringPodLabel = false })
				cluster.Spec.LabelConfig.IncludePodTemplateGenerationLabel = new(true)
				hash, err = internal.GetPodGenerationHash(cluster, fdbv1beta2.ProcessClassStorage)
				Expect(err).NotTo(HaveOccurred())
				groups := cluster.Status.ProcessGroups
				retiring = cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)[0]
				// The existing pod and its replacement have the same template.
				pod := &corev1.Pod{}
				key := client.ObjectKey{
					Namespace: cluster.Namespace,
					Name:      retiring.GetPodName(cluster),
				}
				Expect(k8sClient.Get(context.TODO(), key, pod)).To(Succeed())
				pod.Labels[fdbv1beta2.PodTemplateGenerationLabel] = hash
				Expect(k8sClient.Update(context.TODO(), pod)).To(Succeed())
				retiring.MarkForRemoval()
				cluster.Status.ProcessGroups = append(
					[]*fdbv1beta2.ProcessGroupStatus{processGroupWithoutPod},
					groups[:len(groups)-1]...)
				original := clusterReconciler.Client
				DeferCleanup(func() { clusterReconciler.Client = original })
				clusterReconciler.Client = interceptor.NewClient(k8sClient, interceptor.Funcs{
					Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
						old := &corev1.Pod{}
						Expect(c.Get(ctx, key, old)).To(Succeed())
						Expect(old.Labels[fdbv1beta2.PodTemplateGenerationLabel]).To(Equal(
							fdbv1beta2.PodTemplateGenerationRemovalValue,
						))
						Expect(
							obj.GetLabels()[fdbv1beta2.PodTemplateGenerationLabel],
						).To(Equal(hash))
						return c.Create(ctx, obj, opts...)
					},
				})
			})

			It("labels the retiring pod before creating the replacement", func() {
				Expect(requeue).To(BeNil())
				expectNewPodToHaveBeenCreated(initialPods, newPods, cluster, newProcessGroupID)
			})

			When("the label update fails", func() {
				BeforeEach(func() {
					clusterReconciler.Client = interceptor.NewClient(k8sClient, interceptor.Funcs{
						Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
							if obj.GetName() == retiring.GetPodName(cluster) {
								return errors.New("label update failed")
							}
							return c.Update(ctx, obj, opts...)
						},
					})
				})

				When("the operator flag is disabled", func() {
					BeforeEach(func() {
						clusterReconciler.EnableRetiringPodLabel = false
					})

					It(
						"leaves the running pod in its generation and creates the replacement",
						func() {
							Expect(requeue).To(BeNil())
							expectNewPodToHaveGenerationLabel(
								newPods,
								retiring.ProcessGroupID,
								hash,
							)
							expectNewPodToHaveGenerationLabel(newPods, newProcessGroupID, hash)
						},
					)
				})

				When("the cluster disables generation labels", func() {
					BeforeEach(func() {
						cluster.Spec.LabelConfig.IncludePodTemplateGenerationLabel = nil
					})

					It("skips the update and creates the replacement without a label", func() {
						Expect(requeue).To(BeNil())
						Expect(newPods.Items).To(ContainElement(And(
							HaveField("Name", processGroupWithoutPod.GetPodName(cluster)),
							HaveField(
								"Labels",
								Not(HaveKey(fdbv1beta2.PodTemplateGenerationLabel)),
							),
						)))
					})
				})

				It("defers creation until the update succeeds", func() {
					Expect(requeue).NotTo(BeNil())
					Expect(requeue.curError).To(MatchError(ContainSubstring("label update failed")))
					Expect(newPods.Items).To(HaveLen(len(initialPods.Items)))
				})

				When("another storage pod is retiring and a stateless pod is missing", func() {
					var other *fdbv1beta2.ProcessGroupStatus

					BeforeEach(func() {
						other = cluster.Status.ProcessGroupsByProcessClass(fdbv1beta2.ProcessClassStorage)[2]
						other.MarkForRemoval()
						cluster.Status.ProcessGroups = append(
							cluster.Status.ProcessGroups,
							fdbv1beta2.NewProcessGroupStatus(
								"stateless-999999",
								fdbv1beta2.ProcessClassStateless,
								nil,
							),
						)
					})

					It("labels the other retiring pod and still creates the stateless pod", func() {
						Expect(requeue).NotTo(BeNil())
						Expect(newPods.Items).To(ContainElement(And(
							HaveField("Name", other.GetPodName(cluster)),
							HaveField(
								"Labels",
								HaveKeyWithValue(
									fdbv1beta2.PodTemplateGenerationLabel,
									fdbv1beta2.PodTemplateGenerationRemovalValue,
								),
							),
						)))
						Expect(newPods.Items).To(HaveLen(len(initialPods.Items) + 1))
						Expect(newPods.Items).To(ContainElement(HaveField(
							"Labels",
							HaveKeyWithValue(
								fdbv1beta2.FDBProcessGroupIDLabel,
								"stateless-999999",
							),
						)))
					})
				})
			})
		})

		When("the process group is being removed", func() {
			BeforeEach(func() {
				processGroupWithoutPod.MarkForRemoval()
			})

			When("the process group is excluded", func() {
				BeforeEach(func() {
					// When the system is actually running, this would previously have been set by
					// the `removeProcessGroups` subreconciler and saved in the cluster status,
					// which would then be visible to the next run of the `addPods` subreconciler.
					processGroupWithoutPod.SetExclude()
				})

				It("should not requeue", func() {
					Expect(requeue).To(BeNil())
				})

				It("should not create any pods", func() {
					Expect(newPods.Items).To(HaveLen(len(initialPods.Items)))
				})
			})

			When("the process group is not excluded", func() {
				It("should not requeue", func() {
					Expect(requeue).To(BeNil())
				})

				It("should create an extra pod", func() {
					expectNewPodToHaveBeenCreated(initialPods, newPods, cluster, newProcessGroupID)
				})
			})
		})

		When("the pod-template-generation label is enabled", func() {
			BeforeEach(func() {
				cluster.Spec.LabelConfig.IncludePodTemplateGenerationLabel = new(true)
			})

			It("should stamp the created pod with the generation hash", func() {
				hash, hashErr := internal.GetPodGenerationHash(
					cluster,
					fdbv1beta2.ProcessClassStorage,
				)
				Expect(hashErr).NotTo(HaveOccurred())
				expectNewPodToHaveGenerationLabel(newPods, newProcessGroupID, hash)
			})

			When("the process group is being removed", func() {
				BeforeEach(func() {
					processGroupWithoutPod.MarkForRemoval()
				})

				It("should stamp the created pod with the removal sentinel", func() {
					expectNewPodToHaveGenerationLabel(
						newPods,
						newProcessGroupID,
						fdbv1beta2.PodTemplateGenerationRemovalValue,
					)
				})
			})
		})
	})
})

func expectNewPodToHaveBeenCreated(
	initialPods *corev1.PodList,
	newPods *corev1.PodList,
	cluster *fdbv1beta2.FoundationDBCluster,
	newProcessGroup fdbv1beta2.ProcessGroupID,
) {
	Expect(newPods.Items).To(HaveLen(len(initialPods.Items) + 1))
	var podHaveBeenChecked bool

	expectedPodName := string("operator-test-1-" + newProcessGroup)
	for _, pod := range newPods.Items {
		if pod.Name != expectedPodName {
			continue
		}

		Expect(pod.Name).To(Equal(expectedPodName))
		Expect(pod.Labels[fdbv1beta2.FDBProcessGroupIDLabel]).To(Equal(string(newProcessGroup)))
		Expect(
			pod.Labels[fdbv1beta2.FDBProcessClassLabel],
		).To(Equal(string(fdbv1beta2.ProcessClassStorage)))
		Expect(
			pod.OwnerReferences,
		).To(Equal(internal.BuildOwnerReference(cluster.TypeMeta, cluster.ObjectMeta)))
		podHaveBeenChecked = true
		break
	}

	Expect(podHaveBeenChecked).To(BeTrue())
}

func expectNewPodToHaveGenerationLabel(
	newPods *corev1.PodList,
	newProcessGroup fdbv1beta2.ProcessGroupID,
	expectedValue string,
) {
	expectedPodName := string("operator-test-1-" + newProcessGroup)
	var podHaveBeenChecked bool
	for _, pod := range newPods.Items {
		if pod.Name != expectedPodName {
			continue
		}

		Expect(pod.Labels).To(HaveKeyWithValue(
			fdbv1beta2.PodTemplateGenerationLabel,
			expectedValue,
		))
		podHaveBeenChecked = true
		break
	}

	Expect(podHaveBeenChecked).To(BeTrue())
}
