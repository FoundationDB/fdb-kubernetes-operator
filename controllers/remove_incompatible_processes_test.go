/*
 * remove_incompatible_processes_test.go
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
	"net"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient/mock"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/podmanager"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	ctrlClient "sigs.k8s.io/controller-runtime/pkg/client"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("restart_incompatible_pods", func() {
	DescribeTable(
		"when running check if process groups contain incompatible connections",
		func(incompatibleConnections map[string]fdbv1beta2.None, addresses []string, expected bool) {
			Expect(isIncompatible(incompatibleConnections, addresses)).To(Equal(expected))
		},
		Entry("empty incompatible map",
			map[string]fdbv1beta2.None{},
			[]string{"1.1.1.1"},
			false),
		Entry("nil incompatible map",
			nil,
			[]string{"1.1.1.1"},
			false),
		Entry("incompatible map contains another address",
			map[string]fdbv1beta2.None{
				"1.1.1.2": {},
			},
			[]string{"1.1.1.1"},
			false),
		Entry("incompatible map contains matching address",
			map[string]fdbv1beta2.None{
				"1.1.1.1": {},
			},
			[]string{"1.1.1.1"},
			true),
		Entry("the Pod has no address",
			map[string]fdbv1beta2.None{
				"1.1.1.1": {},
			},
			[]string{""},
			false),
		Entry("the Pod and the incompatible connection have no address",
			map[string]fdbv1beta2.None{
				"": {},
			},
			[]string{""},
			false),
	)

	DescribeTable(
		"when parsing incompatible connections",
		func(status *fdbv1beta2.FoundationDBStatus, expected map[string]fdbv1beta2.None) {
			Expect(parseIncompatibleConnections(logr.Discard(), status, nil)).To(Equal(expected))
		},
		Entry("empty incompatible map",
			&fdbv1beta2.FoundationDBStatus{
				Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{},
			},
			map[string]fdbv1beta2.None{}),
		Entry("incompatible map contains one address which is missing from the processes list",
			&fdbv1beta2.FoundationDBStatus{
				Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
					IncompatibleConnections: []string{
						"1.1.1.1:0:tls",
					},
					Processes: map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
						"2": {
							Address: fdbv1beta2.ProcessAddress{
								IPAddress: net.ParseIP("1.1.1.2"),
							},
						},
						"3": {
							Address: fdbv1beta2.ProcessAddress{
								IPAddress: net.ParseIP("1.1.1.3"),
							},
						},
					},
				},
			},
			map[string]fdbv1beta2.None{"1.1.1.1": {}}),
		Entry("incompatible map contains multiple addresses but only one is missing",
			&fdbv1beta2.FoundationDBStatus{
				Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
					IncompatibleConnections: []string{
						"1.1.1.1:0:tls",
						"1.1.1.2:0:tls",
					},
					Processes: map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
						"2": {
							Address: fdbv1beta2.ProcessAddress{
								IPAddress: net.ParseIP("1.1.1.2"),
							},
						},
						"3": {
							Address: fdbv1beta2.ProcessAddress{
								IPAddress: net.ParseIP("1.1.1.3"),
							},
						},
					},
				},
			},
			map[string]fdbv1beta2.None{"1.1.1.1": {}}),
	)

	When("running a reconcile for the restart incompatible process reconciler", func() {
		var cluster *fdbv1beta2.FoundationDBCluster
		var initialCount int

		BeforeEach(func() {
			cluster = internal.CreateDefaultCluster()
			err := k8sClient.Create(context.TODO(), cluster)
			Expect(err).NotTo(HaveOccurred())

			result, err := reconcileCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())

			generation, err := reloadCluster(cluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(generation).To(Equal(int64(1)))

			pods := &corev1.PodList{}
			err = k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
			Expect(err).NotTo(HaveOccurred())
			initialCount = len(pods.Items)
		})

		JustBeforeEach(func() {
			err := processIncompatibleProcesses(
				context.TODO(),
				clusterReconciler,
				logr.Discard(),
				cluster,
				nil,
			)
			Expect(err).NotTo(HaveOccurred())
		})

		When("the subreconciler is enabled", func() {
			BeforeEach(func() {
				clusterReconciler.EnableRestartIncompatibleProcesses = true
				adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
				Expect(err).NotTo(HaveOccurred())
				adminClient.FrozenStatus = &fdbv1beta2.FoundationDBStatus{
					Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
						IncompatibleConnections: []string{},
					},
				}
			})

			When("no incompatible processes are reported", func() {
				BeforeEach(func() {
					adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
					Expect(err).NotTo(HaveOccurred())
					adminClient.FrozenStatus = &fdbv1beta2.FoundationDBStatus{
						Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
							IncompatibleConnections: []string{},
						},
					}
				})

				It("should have no deletions", func() {
					pods := &corev1.PodList{}
					err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
					Expect(err).NotTo(HaveOccurred())
					Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
				})
			})

			When("no matching incompatible processes are reported", func() {
				BeforeEach(func() {
					adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
					Expect(err).NotTo(HaveOccurred())
					adminClient.FrozenStatus = &fdbv1beta2.FoundationDBStatus{
						Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
							IncompatibleConnections: []string{
								"192.192.192.192:4500:tls",
							},
						},
					}
				})

				It("should have no deletions", func() {
					pods := &corev1.PodList{}
					err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
					Expect(err).NotTo(HaveOccurred())
					Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
				})
			})

			When("matching incompatible processes are reported", func() {
				BeforeEach(func() {
					adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
					Expect(err).NotTo(HaveOccurred())
					adminClient.FrozenStatus = &fdbv1beta2.FoundationDBStatus{
						Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
							DatabaseStatus: fdbv1beta2.FoundationDBStatusClientDBStatus{
								Available: true,
							},
						},
						Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
							FaultTolerance: fdbv1beta2.FaultTolerance{
								MaxZoneFailuresWithoutLosingAvailability: 2,
								MaxZoneFailuresWithoutLosingData:         2,
							},
							IncompatibleConnections: []string{
								cluster.Status.ProcessGroups[0].Addresses[0] + ":4500:tls",
							},
						},
					}
				})

				It("should have one deletion", func() {
					pods := &corev1.PodList{}
					err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
					Expect(err).NotTo(HaveOccurred())
					Expect(len(pods.Items)).To(BeNumerically("==", initialCount-1))
				})

				When(
					"matching incompatible processes are reported but are reported as processes",
					func() {
						BeforeEach(func() {
							adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
							Expect(err).NotTo(HaveOccurred())
							adminClient.FrozenStatus.Cluster.Processes = map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
								"1": {
									Address: fdbv1beta2.ProcessAddress{
										IPAddress: net.ParseIP(
											cluster.Status.ProcessGroups[0].Addresses[0],
										),
									},
								},
							}
						})

						It("should have no deletions", func() {
							pods := &corev1.PodList{}
							err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
							Expect(err).NotTo(HaveOccurred())
							Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
						})
					},
				)

				When(
					"the process group is marked for removal and its Pod was recreated with another address",
					func() {
						BeforeEach(func() {
							processGroup := cluster.Status.ProcessGroups[0]
							processGroup.MarkForRemoval()
							oldAddress := processGroup.Addresses[0]

							pod := &corev1.Pod{}
							Expect(k8sClient.Get(context.Background(), ctrlClient.ObjectKey{
								Namespace: cluster.Namespace,
								Name:      processGroup.GetPodName(cluster),
							}, pod)).To(Succeed())
							Expect(k8sClient.Delete(context.Background(), pod)).To(Succeed())
							pod.ResourceVersion = ""
							pod.Status = corev1.PodStatus{}
							Expect(k8sClient.Create(context.Background(), pod)).To(Succeed())
							Expect(pod.Status.PodIP).NotTo(Equal(oldAddress))

							// The status update keeps the old address for a process group that is marked for removal.
							processGroup.AddAddresses(
								podmanager.GetPublicIPs(pod, logr.Discard()),
								processGroup.IsMarkedForRemoval(),
							)
							Expect(
								processGroup.Addresses,
							).To(ConsistOf(oldAddress, pod.Status.PodIP))
						})

						It("should have no deletions", func() {
							pods := &corev1.PodList{}
							err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
							Expect(err).NotTo(HaveOccurred())
							Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
						})

						When("the current Pod is reported as incompatible too", func() {
							var podKey ctrlClient.ObjectKey

							BeforeEach(func() {
								podKey = ctrlClient.ObjectKey{
									Namespace: cluster.Namespace,
									Name:      cluster.Status.ProcessGroups[0].GetPodName(cluster),
								}
								pod := &corev1.Pod{}
								Expect(
									k8sClient.Get(context.Background(), podKey, pod),
								).To(Succeed())

								adminClient, err := mock.NewMockAdminClientUncast(
									cluster,
									k8sClient,
								)
								Expect(err).NotTo(HaveOccurred())
								adminClient.FrozenStatus.Cluster.IncompatibleConnections = append(
									adminClient.FrozenStatus.Cluster.IncompatibleConnections,
									pod.Status.PodIP+":4500:tls",
								)
							})

							It("should delete the Pod", func() {
								pods := &corev1.PodList{}
								err := k8sClient.List(
									context.TODO(),
									pods,
									getListOptions(cluster)...)
								Expect(err).NotTo(HaveOccurred())
								Expect(len(pods.Items)).To(BeNumerically("==", initialCount-1))
								Expect(
									k8serrors.IsNotFound(
										k8sClient.Get(context.TODO(), podKey, &corev1.Pod{}),
									),
								).To(BeTrue())
							})
						})
					},
				)

				When("the Pod has a new address that the process group does not have yet", func() {
					var podKey ctrlClient.ObjectKey

					BeforeEach(func() {
						processGroup := cluster.Status.ProcessGroups[0]
						oldAddress := processGroup.Addresses[0]
						newAddress := "192.0.2.1"
						podKey = ctrlClient.ObjectKey{
							Namespace: cluster.Namespace,
							Name:      processGroup.GetPodName(cluster),
						}

						pod := &corev1.Pod{}
						Expect(k8sClient.Get(context.Background(), podKey, pod)).To(Succeed())
						pod.Status.PodIP = newAddress
						pod.Status.PodIPs = []corev1.PodIP{{IP: newAddress}}
						Expect(k8sClient.Status().Update(context.Background(), pod)).To(Succeed())
						Expect(
							podmanager.GetPublicIPs(pod, logr.Discard()),
						).To(ConsistOf(newAddress))
						Expect(processGroup.Addresses).To(ConsistOf(oldAddress))

						adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
						Expect(err).NotTo(HaveOccurred())
						adminClient.FrozenStatus.Cluster.IncompatibleConnections = []string{
							newAddress + ":4500:tls",
						}
					})

					It("should delete the Pod", func() {
						pods := &corev1.PodList{}
						err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
						Expect(err).NotTo(HaveOccurred())
						Expect(len(pods.Items)).To(BeNumerically("==", initialCount-1))
						Expect(
							k8serrors.IsNotFound(
								k8sClient.Get(context.TODO(), podKey, &corev1.Pod{}),
							),
						).To(BeTrue())
					})
				})

				When("the Pod was recreated and has no address yet", func() {
					BeforeEach(func() {
						processGroup := cluster.Status.ProcessGroups[0]
						oldAddress := processGroup.Addresses[0]

						pod := &corev1.Pod{}
						Expect(k8sClient.Get(context.Background(), ctrlClient.ObjectKey{
							Namespace: cluster.Namespace,
							Name:      processGroup.GetPodName(cluster),
						}, pod)).To(Succeed())
						pod.Status.PodIP = ""
						pod.Status.PodIPs = nil
						Expect(k8sClient.Status().Update(context.Background(), pod)).To(Succeed())

						// The status update keeps the old address until the Pod has a new one.
						processGroup.AddAddresses(
							podmanager.GetPublicIPs(pod, logr.Discard()),
							processGroup.IsMarkedForRemoval(),
						)
						Expect(processGroup.IsMarkedForRemoval()).To(BeFalse())
						Expect(processGroup.Addresses).To(ConsistOf(oldAddress))
					})

					It("should have no deletions", func() {
						pods := &corev1.PodList{}
						err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
						Expect(err).NotTo(HaveOccurred())
						Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
					})
				})

				When("the cluster is currently upgraded", func() {
					BeforeEach(func() {
						cluster.Spec.Version = fdbv1beta2.Versions.NextMajorVersion.String()
						err := k8sClient.Update(context.Background(), cluster)
						Expect(err).NotTo(HaveOccurred())
					})

					It("should have no deletions", func() {
						pods := &corev1.PodList{}
						err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
						Expect(err).NotTo(HaveOccurred())
						Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
					})
				})
			})
		})

		When(
			"matching incompatible processes are reported and the subreconciler is disabled",
			func() {
				BeforeEach(func() {
					clusterReconciler.EnableRestartIncompatibleProcesses = false
					adminClient, err := mock.NewMockAdminClientUncast(cluster, k8sClient)
					Expect(err).NotTo(HaveOccurred())
					adminClient.FrozenStatus = &fdbv1beta2.FoundationDBStatus{
						Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
							DatabaseStatus: fdbv1beta2.FoundationDBStatusClientDBStatus{
								Available: true,
							},
						},
						Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
							FaultTolerance: fdbv1beta2.FaultTolerance{
								MaxZoneFailuresWithoutLosingAvailability: 2,
								MaxZoneFailuresWithoutLosingData:         2,
							},
							IncompatibleConnections: []string{
								cluster.Status.ProcessGroups[0].Addresses[0] + ":4500:tls",
							},
						},
					}
				})

				It("should have no deletions", func() {
					pods := &corev1.PodList{}
					err := k8sClient.List(context.TODO(), pods, getListOptions(cluster)...)
					Expect(err).NotTo(HaveOccurred())
					Expect(len(pods.Items)).To(BeNumerically("==", initialCount))
				})
			},
		)
	})
})
