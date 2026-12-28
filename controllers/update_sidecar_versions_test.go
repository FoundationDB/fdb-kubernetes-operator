/*
 * update_sidecar_versions_test.go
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
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient/mock"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/podmanager"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func createClusterSpec(
	sidecarOverrides fdbv1beta2.ContainerOverrides,
	processes map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessSettings,
) *fdbv1beta2.FoundationDBCluster {
	cluster := internal.CreateDefaultCluster()

	cluster.Spec.SidecarContainer = sidecarOverrides
	cluster.Spec.Processes = processes

	return cluster
}

// podReadRecorder records the names of the Pods that a reconciler reads.
type podReadRecorder struct {
	podmanager.StandardPodLifecycleManager
	names []string
}

func (recorder *podReadRecorder) GetPod(
	ctx context.Context,
	r client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	name string,
) (*corev1.Pod, error) {
	recorder.names = append(recorder.names, name)

	return recorder.StandardPodLifecycleManager.GetPod(ctx, r, cluster, name)
}

var _ = Describe("update_sidecar_versions", func() {
	Context("When fetching the sidecar image", func() {
		type testCase struct {
			pClass   fdbv1beta2.ProcessClass
			cluster  *fdbv1beta2.FoundationDBCluster
			hasError bool
		}

		DescribeTable("should return the correct image",
			func(input testCase, expected string) {
				err := internal.NormalizeClusterSpec(input.cluster, internal.DeprecationOptions{})
				Expect(err).NotTo(HaveOccurred())

				image, err := internal.GetSidecarImage(input.cluster, input.pClass)
				if input.hasError {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).NotTo(HaveOccurred())
				}

				Expect(image).To(Equal(expected))
			},
			Entry("only defaults used",
				testCase{
					pClass: fdbv1beta2.ProcessClassStorage,
					cluster: createClusterSpec(
						fdbv1beta2.ContainerOverrides{},
						map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessSettings{}),
					hasError: false,
				}, "foundationdb/foundationdb-kubernetes-sidecar:7.1.57-1"),
			Entry("sidecar override is set",
				testCase{
					pClass: fdbv1beta2.ProcessClassStorage,
					cluster: createClusterSpec(
						fdbv1beta2.ContainerOverrides{
							ImageConfigs: []fdbv1beta2.ImageConfig{{BaseImage: "sidecar-override"}},
						},
						map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessSettings{},
					),
					hasError: false,
				}, "sidecar-override:7.1.57-1"),
			Entry("settings override sidecar",
				testCase{
					pClass: fdbv1beta2.ProcessClassStorage,
					cluster: createClusterSpec(
						fdbv1beta2.ContainerOverrides{
							ImageConfigs: []fdbv1beta2.ImageConfig{{BaseImage: "sidecar-override"}},
						},
						map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessSettings{
							fdbv1beta2.ProcessClassGeneral: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{
										Containers: []corev1.Container{
											{
												Name:  fdbv1beta2.SidecarContainerName,
												Image: "settings-override",
											},
										},
									},
								},
							},
						},
					),
					hasError: false,
				}, "settings-override:7.1.57-1"),
			Entry("settings override sidecar with tag without override",
				testCase{
					pClass: fdbv1beta2.ProcessClassStorage,
					cluster: createClusterSpec(
						fdbv1beta2.ContainerOverrides{
							ImageConfigs: []fdbv1beta2.ImageConfig{{BaseImage: "sidecar-override"}},
						},
						map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessSettings{
							fdbv1beta2.ProcessClassGeneral: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{
										Containers: []corev1.Container{
											{
												Name:  fdbv1beta2.SidecarContainerName,
												Image: "settings-override:1.2.3",
											},
										},
									},
								},
							},
						},
					),
					hasError: true,
				}, ""),
		)
	})

	for _, imageType := range []fdbv1beta2.ImageType{
		fdbv1beta2.ImageTypeSplit,
		fdbv1beta2.ImageTypeUnified,
	} {
		When(fmt.Sprintf("running the reconciler with the %s image", imageType), func() {
			var cluster *fdbv1beta2.FoundationDBCluster
			var adminClient *mock.AdminClient
			var processGroup *fdbv1beta2.ProcessGroupStatus

			runningVersion := fdbv1beta2.Versions.Default.String()
			newVersion := fdbv1beta2.Versions.NextMajorVersion.String()

			sidecarImage := func(version string) string {
				if imageType == fdbv1beta2.ImageTypeUnified {
					return fdbv1beta2.FoundationDBKubernetesBaseImage + ":" + version
				}

				return fdbv1beta2.FoundationDBSidecarBaseImage + ":" + version + "-1"
			}

			getPods := func() map[types.UID]corev1.Pod {
				podList := &corev1.PodList{}
				Expect(
					k8sClient.List(context.Background(), podList, getListOptions(cluster)...),
				).To(Succeed())
				Expect(podList.Items).To(HaveLen(len(cluster.Status.ProcessGroups)))

				pods := make(map[types.UID]corev1.Pod, len(podList.Items))
				for _, pod := range podList.Items {
					pods[pod.UID] = pod
				}

				return pods
			}

			getSidecarImages := func() map[types.UID]string {
				images := make(map[types.UID]string)
				for uid, pod := range getPods() {
					for _, container := range pod.Spec.Containers {
						if container.Name == fdbv1beta2.SidecarContainerName {
							images[uid] = container.Image
						}
					}
				}

				return images
			}

			getEvents := func() int {
				events := &corev1.EventList{}
				Expect(k8sClient.List(context.Background(), events)).To(Succeed())

				var count int
				for _, event := range events.Items {
					if event.InvolvedObject.UID == cluster.UID &&
						event.Reason == "SidecarUpgraded" {
						count++
					}
				}

				return count
			}

			run := func(reconcilers ...clusterSubReconciler) {
				for _, reconciler := range reconcilers {
					req := reconciler.reconcile(
						context.Background(),
						clusterReconciler,
						cluster,
						nil,
						globalControllerLogger,
					)
					// The updateStatus reconciler requests another run as long as the cluster is not fully reconciled.
					if req != nil {
						Expect(req.curError).NotTo(HaveOccurred())
						Expect(req.delayedRequeue).To(BeTrue())
					}
				}
			}

			// getReadPods runs the reconciler and returns the names of the Pods that it reads.
			getReadPods := func() []string {
				recorder := &podReadRecorder{}
				podLifecycleManager := clusterReconciler.PodLifecycleManager
				clusterReconciler.PodLifecycleManager = recorder
				defer func() {
					clusterReconciler.PodLifecycleManager = podLifecycleManager
				}()
				run(updateSidecarVersions{})

				return recorder.names
			}

			updateVersion := func(version string) {
				cluster.Spec.Version = version
				Expect(k8sClient.Update(context.Background(), cluster)).To(Succeed())
			}

			// recreatePod creates the Pod again, like the addPods reconciler does it before the cluster status is fetched.
			// The new Pod doesn't have a process.
			recreatePod := func() types.UID {
				pod, err := clusterReconciler.PodLifecycleManager.GetPod(
					context.Background(),
					k8sClient,
					cluster,
					processGroup.GetPodName(cluster),
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Delete(context.Background(), pod)).To(Succeed())
				adminClient.MockMissingProcessGroup(processGroup.ProcessGroupID, true)
				run(addPods{})

				newPod, err := clusterReconciler.PodLifecycleManager.GetPod(
					context.Background(),
					k8sClient,
					cluster,
					processGroup.GetPodName(cluster),
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(newPod.UID).NotTo(Equal(pod.UID))

				return newPod.UID
			}

			restartProcesses := func() {
				for _, currentProcessGroup := range cluster.Status.ProcessGroups {
					adminClient.VersionProcessGroups[currentProcessGroup.ProcessGroupID] = cluster.Spec.Version
				}
			}

			changeBaseImage := func() {
				imageConfigs := []fdbv1beta2.ImageConfig{{BaseImage: "override"}}
				if imageType == fdbv1beta2.ImageTypeUnified {
					cluster.Spec.MainContainer.ImageConfigs = imageConfigs
				} else {
					cluster.Spec.SidecarContainer.ImageConfigs = imageConfigs
				}
				Expect(k8sClient.Update(context.Background(), cluster)).To(Succeed())
			}

			BeforeEach(func() {
				cluster = internal.CreateDefaultCluster()
				cluster.Spec.ImageType = &imageType
				Expect(setupClusterForTest(cluster)).To(Succeed())

				var err error
				adminClient, err = mock.NewMockAdminClientUncast(cluster, k8sClient)
				Expect(err).NotTo(HaveOccurred())

				processGroup = internal.PickProcessGroups(
					cluster,
					fdbv1beta2.ProcessClassStorage,
					1,
				)[0]
				Expect(getSidecarImages()).To(
					HaveEach(sidecarImage(runningVersion)),
				)
			})

			When("a Pod is created before the running version is updated", func() {
				var newPod types.UID
				var podsBefore map[types.UID]corev1.Pod
				var deleteNewPod bool

				BeforeEach(func() {
					deleteNewPod = false
				})

				JustBeforeEach(func() {
					updateVersion(newVersion)
					run(updateSidecarVersions{})
					Expect(getSidecarImages()).To(
						HaveEach(sidecarImage(newVersion)),
					)

					restartProcesses()
					newPod = recreatePod()
					podsBefore = getPods()
					Expect(
						getSidecarImages(),
					).To(HaveKeyWithValue(newPod, sidecarImage(runningVersion)))

					run(updateStatus{})
					Expect(cluster.Status.RunningVersion).To(Equal(newVersion))
					if deleteNewPod {
						pod := podsBefore[newPod]
						Expect(k8sClient.MockStuckTermination(&pod, true)).To(Succeed())
						Expect(k8sClient.Delete(context.Background(), &pod)).To(Succeed())
					}
					run(updateSidecarVersions{})
				})

				expectSidecarUpdateOfNewPod := func() {
					Expect(getSidecarImages()).To(
						HaveEach(sidecarImage(newVersion)),
					)

					for uid, pod := range getPods() {
						Expect(podsBefore).To(HaveKey(uid))
						before := podsBefore[uid]
						if uid == newPod {
							Expect(pod.Generation).To(Equal(before.Generation + 1))
						} else {
							Expect(pod.ResourceVersion).To(Equal(before.ResourceVersion))
						}
						// The updatePods reconciler has to recreate the Pod with the new version later.
						Expect(
							pod.Annotations,
						).To(HaveKeyWithValue(fdbv1beta2.LastSpecKey, before.Annotations[fdbv1beta2.LastSpecKey]))
						Expect(
							pod.Spec.Containers[0].Image,
						).To(Equal(before.Spec.Containers[0].Image))
						Expect(pod.Spec.Containers[0].Image).To(HaveSuffix(":" + runningVersion))
					}
				}

				It("should update the sidecar of this Pod only", func() {
					expectSidecarUpdateOfNewPod()
				})

				It("should report the update once", func() {
					events := getEvents()
					run(updateStatus{}, updateSidecarVersions{})
					Expect(getEvents()).To(Equal(events))
				})

				When("this Pod is already marked for deletion", func() {
					BeforeEach(func() {
						deleteNewPod = true
					})

					It("should not update its sidecar", func() {
						Expect(getPods()[newPod].DeletionTimestamp).NotTo(BeNil())
						Expect(
							getSidecarImages(),
						).To(HaveKeyWithValue(newPod, sidecarImage(runningVersion)))
					})
				})

				if imageType == fdbv1beta2.ImageTypeUnified {
					When("the monitor version is changed together with the version", func() {
						BeforeEach(func() {
							cluster.Spec.MainContainer.MonitorVersion = new(newVersion)
						})

						It("should update the sidecar of this Pod only", func() {
							Expect(cluster.UsePinnedMainContainerImage()).To(BeTrue())
							expectSidecarUpdateOfNewPod()
						})
					})
				}
			})

			When("a Pod is created during an upgrade that is reverted before it started", func() {
				BeforeEach(func() {
					updateVersion(newVersion)
					// The checkClientCompatibility reconciler stops the reconciliation before the sidecars are updated.
					newPod := recreatePod()
					updateVersion(runningVersion)
					run(updateStatus{}, updateSidecarVersions{})
					Expect(getPods()).To(HaveKey(newPod))
				})

				It("should have the sidecar of the running version", func() {
					Expect(cluster.Status.RunningVersion).To(Equal(runningVersion))
					Expect(getSidecarImages()).To(
						HaveEach(sidecarImage(runningVersion)),
					)
				})
			})

			When("the cluster is not upgraded", func() {
				It("should not read the Pods with the correct sidecar image", func() {
					adminClient.MockMissingProcessGroup(processGroup.ProcessGroupID, true)
					run(updateStatus{})
					Expect(
						processGroup.GetConditionTime(fdbv1beta2.MissingProcesses),
					).NotTo(BeNil())
					Expect(getReadPods()).To(BeEmpty())
				})
			})

			When("the image of the sidecar is changed without an upgrade", func() {
				var imagesBefore map[types.UID]string

				BeforeEach(func() {
					imagesBefore = getSidecarImages()
					adminClient.MockMissingProcessGroup(processGroup.ProcessGroupID, true)
					changeBaseImage()
					run(updateStatus{}, updateSidecarVersions{})
				})

				It("should only read the Pod of the process group that misses a process", func() {
					Expect(getReadPods()).To(ConsistOf(processGroup.GetPodName(cluster)))
				})

				It("should recreate the Pods with the updatePods reconciler", func() {
					for _, currentProcessGroup := range cluster.Status.ProcessGroups {
						Expect(
							currentProcessGroup.GetConditionTime(fdbv1beta2.IncorrectSidecarImage),
						).NotTo(BeNil())
					}
					Expect(getSidecarImages()).To(Equal(imagesBefore))

					adminClient.MockMissingProcessGroup(processGroup.ProcessGroupID, false)
					_, err := reconcileCluster(cluster)
					Expect(err).NotTo(HaveOccurred())
					_, err = reloadCluster(cluster)
					Expect(err).NotTo(HaveOccurred())

					images := getSidecarImages()
					Expect(images).To(HaveEach(HavePrefix("override:" + runningVersion)))
					for uid := range images {
						Expect(imagesBefore).NotTo(HaveKey(uid))
					}
				})
			})

			When(
				"the image of the sidecar is changed before the Pods are recreated with the new version",
				func() {
					BeforeEach(func() {
						updateVersion(newVersion)
						run(updateSidecarVersions{})
						restartProcesses()
						run(updateStatus{})
						Expect(cluster.Status.RunningVersion).To(Equal(newVersion))
						changeBaseImage()
						run(updateStatus{}, updateSidecarVersions{})
					})

					It("should not update the sidecars", func() {
						Expect(getSidecarImages()).To(
							HaveEach(sidecarImage(newVersion)),
						)
					})
				},
			)
		})
	}
})
