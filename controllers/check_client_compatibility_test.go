/*
 * check_client_compatibility_test.go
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
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient/mock"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("check client compatibility", func() {
	When("getting the list of unsupported clients from the cluster status json", func() {
		var unsupportedClients []string
		var ignoredLogGroups map[fdbv1beta2.LogGroup]fdbv1beta2.None
		var status *fdbv1beta2.FoundationDBStatus

		BeforeEach(func() {
			status = &fdbv1beta2.FoundationDBStatus{
				Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
					Clients: fdbv1beta2.FoundationDBStatusClusterClientInfo{
						SupportedVersions: []fdbv1beta2.FoundationDBStatusSupportedVersion{
							{
								ClientVersion: "Unknown",
								ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
									{
										Address:  "10.1.38.92:52762",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.92:56406",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:43346",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:43354",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:51458",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:51472",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:59442",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:59942",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:60222",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:60230",
										LogGroup: "default",
									},
								},
								MaxProtocolClients: nil,
								ProtocolVersion:    "Unknown",
								SourceVersion:      "Unknown",
							},
							{
								ClientVersion: "6.1.8",
								ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
									{
										Address:  "10.1.38.106:35640",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36128",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36802",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:42234",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:49684",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47320",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47388",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:58734",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.103:60222",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:60230",
										LogGroup: "default",
									},
								},
								MaxProtocolClients: nil,
								ProtocolVersion:    "fdb00b061060001",
								SourceVersion:      "bd6b10cbcee08910667194e6388733acd3b80549",
							},
							{
								ClientVersion: "6.2.15",
								ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
									{
										Address:  "10.1.38.106:35640",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36128",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36802",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:42234",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:49684",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47320",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47388",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:58734",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.18.249:34874",
										LogGroup: "fdb-kubernetes-operator",
									},
									{
										Address:  "10.1.18.249:35022",
										LogGroup: "fdb-kubernetes-operator",
									},
									{
										Address:  "10.1.38.103:60222",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:60230",
										LogGroup: "default",
									},
								},
								MaxProtocolClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
									{
										Address:  "10.1.38.106:35640",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36128",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.106:36802",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:42234",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.107:49684",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47320",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:47388",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.38.108:58734",
										LogGroup: "sample-cluster-client",
									},
									{
										Address:  "10.1.18.249:34874",
										LogGroup: "fdb-kubernetes-operator",
									},
									{
										Address:  "10.1.18.249:35022",
										LogGroup: "fdb-kubernetes-operator",
									},
									{
										Address:  "10.1.38.103:60222",
										LogGroup: "default",
									},
									{
										Address:  "10.1.38.103:60230",
										LogGroup: "default",
									},
								},
								ProtocolVersion: "fdb00b062010002",
								SourceVersion:   "20566f2ff06a7e822b30e8cfd91090fbd863a393",
							},
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			var err error
			unsupportedClients, err = getUnsupportedClients(status, "6.3.15", ignoredLogGroups)
			Expect(err).NotTo(HaveOccurred())
		})

		AfterEach(func() {
			unsupportedClients = nil
			ignoredLogGroups = nil
		})

		When("no log groups should be ignored", func() {
			It("should show all clients as unsupported", func() {
				Expect(unsupportedClients).To(ConsistOf([]string{
					"10.1.38.106:35640 (sample-cluster-client)",
					"10.1.38.106:36128 (sample-cluster-client)",
					"10.1.38.106:36802 (sample-cluster-client)",
					"10.1.38.107:42234 (sample-cluster-client)",
					"10.1.38.107:49684 (sample-cluster-client)",
					"10.1.38.108:47320 (sample-cluster-client)",
					"10.1.38.108:47388 (sample-cluster-client)",
					"10.1.38.108:58734 (sample-cluster-client)",
					"10.1.18.249:34874 (fdb-kubernetes-operator)",
					"10.1.18.249:35022 (fdb-kubernetes-operator)",
					"10.1.38.103:60222 (default)",
					"10.1.38.103:60230 (default)",
				}))
			})
		})

		When("the fdb-kubernetes-operator log group should be ignored", func() {
			BeforeEach(func() {
				ignoredLogGroups = map[fdbv1beta2.LogGroup]fdbv1beta2.None{
					"fdb-kubernetes-operator": {},
				}
			})

			It("should show all clients as unsupported", func() {
				Expect(unsupportedClients).To(ConsistOf([]string{
					"10.1.38.106:35640 (sample-cluster-client)",
					"10.1.38.106:36128 (sample-cluster-client)",
					"10.1.38.106:36802 (sample-cluster-client)",
					"10.1.38.107:42234 (sample-cluster-client)",
					"10.1.38.107:49684 (sample-cluster-client)",
					"10.1.38.108:47320 (sample-cluster-client)",
					"10.1.38.108:47388 (sample-cluster-client)",
					"10.1.38.108:58734 (sample-cluster-client)",
					"10.1.38.103:60222 (default)",
					"10.1.38.103:60230 (default)",
				}))
			})
		})

		When("clients are matching the address of running processes", func() {
			BeforeEach(func() {
				status.Cluster.Processes = map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
					"1": {
						Address: fdbv1beta2.ProcessAddress{
							IPAddress: net.ParseIP("10.1.38.103"),
							Port:      4500,
							Flags: map[string]bool{
								"tls": true,
							},
						},
					},
				}

				It("should ignore clients running on the FoundationDB Pod", func() {
					Expect(unsupportedClients).To(ConsistOf([]string{
						"10.1.38.106:35640 (sample-cluster-client)",
						"10.1.38.106:36128 (sample-cluster-client)",
						"10.1.38.106:36802 (sample-cluster-client)",
						"10.1.38.107:42234 (sample-cluster-client)",
						"10.1.38.107:49684 (sample-cluster-client)",
						"10.1.38.108:47320 (sample-cluster-client)",
						"10.1.38.108:47388 (sample-cluster-client)",
						"10.1.38.108:58734 (sample-cluster-client)",
						"10.1.18.249:34874 (fdb-kubernetes-operator)",
						"10.1.18.249:35022 (fdb-kubernetes-operator)",
					}))
				})

				When("the fdb-kubernetes-operator log group should be ignored", func() {
					BeforeEach(func() {
						ignoredLogGroups = map[fdbv1beta2.LogGroup]fdbv1beta2.None{
							"fdb-kubernetes-operator": {},
						}
					})

					It("should show all clients as unsupported", func() {
						Expect(unsupportedClients).To(ConsistOf([]string{
							"10.1.38.106:35640 (sample-cluster-client)",
							"10.1.38.106:36128 (sample-cluster-client)",
							"10.1.38.106:36802 (sample-cluster-client)",
							"10.1.38.107:42234 (sample-cluster-client)",
							"10.1.38.107:49684 (sample-cluster-client)",
							"10.1.38.108:47320 (sample-cluster-client)",
							"10.1.38.108:47388 (sample-cluster-client)",
							"10.1.38.108:58734 (sample-cluster-client)",
						}))
					})
				})
			})
		})

		// todo come up with some additional tests?
		When("the status contains newer versions and the desired version is present", func() {
			BeforeEach(func() {
				status = &fdbv1beta2.FoundationDBStatus{
					Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
						Clients: fdbv1beta2.FoundationDBStatusClusterClientInfo{
							SupportedVersions: []fdbv1beta2.FoundationDBStatusSupportedVersion{
								{
									ClientVersion: "Unknown",
									ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									MaxProtocolClients: nil,
									ProtocolVersion:    "Unknown",
									SourceVersion:      "Unknown",
								},
								{
									ClientVersion: "6.1.8",
									ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									MaxProtocolClients: nil,
									ProtocolVersion:    "fdb00b061060001",
									SourceVersion:      "bd6b10cbcee08910667194e6388733acd3b80549",
								},
								{
									ClientVersion: "6.2.15",
									ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									MaxProtocolClients: nil,
									ProtocolVersion:    "fdb00b062010002",
									SourceVersion:      "20566f2ff06a7e822b30e8cfd91090fbd863a393",
								},

								{
									ClientVersion: "6.3.15",
									ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									MaxProtocolClients: nil,
									ProtocolVersion:    "fdb00b063010001",
									SourceVersion:      "20566f2ff06a7e822b30e8cfd91090fbd863a393",
								},
								{
									ClientVersion: "7.4.2",
									ConnectedClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									MaxProtocolClients: []fdbv1beta2.FoundationDBStatusConnectedClient{
										{
											Address:  "10.1.38.92:52762",
											LogGroup: "default",
										},
										{
											Address:  "10.1.38.103:43346",
											LogGroup: "default",
										},
									},
									ProtocolVersion: "fdb00b074000000",
									SourceVersion:   "eb4d3fe30ecf8481e1ab966b7ef6345eb66efcf8",
								},
							},
						},
					},
				}
			})

			It("should detect everything correctly", func() {
				Expect(unsupportedClients).To(BeEmpty())
			})
		})
	})

	When("the version of a cluster with the unified image changes", func() {
		var cluster *fdbv1beta2.FoundationDBCluster
		var adminClient *mock.AdminClient
		var runningData map[string]string

		getConfigMapData := func() map[string]string {
			desired, err := internal.GetConfigMap(cluster)
			Expect(err).NotTo(HaveOccurred())
			configMap := &corev1.ConfigMap{}
			Expect(
				k8sClient.Get(context.TODO(), client.ObjectKeyFromObject(desired), configMap),
			).To(Succeed())
			return configMap.Data
		}

		BeforeEach(func() {
			clusterReconciler.EnableRecoveryState = true
			cluster = internal.CreateDefaultCluster()
			cluster.Spec.ImageType = new(fdbv1beta2.ImageTypeUnified)
			Expect(setupClusterForTest(cluster)).To(Succeed())

			var err error
			adminClient, err = mock.NewMockAdminClientUncast(cluster, k8sClient)
			Expect(err).NotTo(HaveOccurred())
			runningData = getConfigMapData()
			cluster.Spec.Version = fdbv1beta2.Versions.NextMajorVersion.String()
			Expect(k8sClient.Update(context.TODO(), cluster)).To(Succeed())
		})

		When("a client does not support the new version", func() {
			BeforeEach(func() {
				adminClient.MockClientVersion(
					fdbv1beta2.Versions.Default.String(),
					[]string{"127.0.0.3:85891"},
				)
			})

			It("should not give the configuration of the new version to the pods", func() {
				result, err := reconcileCluster(cluster)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).To(Equal(1 * time.Minute))
				Expect(getConfigMapData()).To(Equal(runningData))
			})
		})

		When("the last recovery is too recent for the status to have all clients", func() {
			BeforeEach(func() {
				adminClient.SecondsSinceLastRecovered = new(5.0)
			})

			It(
				"should wait before it gives the configuration of the new version to the pods",
				func() {
					result, err := reconcileCluster(cluster)
					Expect(err).NotTo(HaveOccurred())
					Expect(result.RequeueAfter).To(Equal(10 * time.Second))
					Expect(getConfigMapData()).To(Equal(runningData))

					adminClient.SecondsSinceLastRecovered = nil
					_, err = reconcileCluster(cluster)
					Expect(err).NotTo(HaveOccurred())
					Expect(getConfigMapData()).NotTo(Equal(runningData))
				},
			)
		})

		When("the last recovery is too recent and the recovery state is disabled", func() {
			BeforeEach(func() {
				clusterReconciler.EnableRecoveryState = false
				adminClient.SecondsSinceLastRecovered = new(5.0)
			})

			It("should not wait", func() {
				_, err := reconcileCluster(cluster)
				Expect(err).NotTo(HaveOccurred())
				Expect(getConfigMapData()).NotTo(Equal(runningData))
			})
		})

		When(
			"the time since the last recovery stays short and a process group has a failure",
			func() {
				var processGroup *fdbv1beta2.ProcessGroupStatus

				setFailureAge := func(condition fdbv1beta2.ProcessGroupConditionType, age time.Duration) {
					processGroup.UpdateCondition(condition, true)
					processGroup.UpdateConditionTime(condition, time.Now().Add(-age).Unix())
					Expect(k8sClient.Status().Update(context.TODO(), cluster)).To(Succeed())
				}

				expectWait := func() {
					result, err := reconcileCluster(cluster)
					Expect(err).NotTo(HaveOccurred())
					Expect(result.RequeueAfter).To(Equal(10 * time.Second))
					Expect(getConfigMapData()).To(Equal(runningData))
				}

				BeforeEach(func() {
					// The status has no time of the last recovery if the read version for it takes too long.
					adminClient.SecondsSinceLastRecovered = new(0.0)
					cluster.Spec.AutomationOptions.Replacements.FailureDetectionTimeSeconds = new(
						7200,
					)
					Expect(k8sClient.Update(context.TODO(), cluster)).To(Succeed())
					processGroup = cluster.Status.ProcessGroups[0]
				})

				When("its PVC is missing", func() {
					getPVC := func() error {
						return k8sClient.Get(
							context.TODO(),
							client.ObjectKey{
								Name:      processGroup.GetPvcName(cluster),
								Namespace: cluster.Namespace,
							},
							&corev1.PersistentVolumeClaim{},
						)
					}

					BeforeEach(func() {
						// A missing Pod is created before the check if the cluster file has DNS names.
						processGroup = internal.PickProcessGroups(
							cluster,
							fdbv1beta2.ProcessClassStorage,
							1,
						)[0]
						Expect(k8sClient.Delete(context.TODO(), &corev1.PersistentVolumeClaim{
							Name:      processGroup.GetPvcName(cluster),
							Namespace: cluster.Namespace,
						})).To(Succeed())
					})

					It("should wait if the failure is recent", func() {
						setFailureAge(fdbv1beta2.MissingPVC, 4*time.Minute)
						expectWait()
						Expect(k8serrors.IsNotFound(getPVC())).To(BeTrue())
					})

					It("should create the PVC if the failure is old", func() {
						setFailureAge(fdbv1beta2.MissingPVC, 6*time.Minute)
						_, err := reconcileCluster(cluster)
						Expect(err).NotTo(HaveOccurred())
						Expect(getPVC()).To(Succeed())
					})
				})

				When("its process is missing", func() {
					BeforeEach(func() {
						adminClient.MockMissingProcessGroup(processGroup.ProcessGroupID, true)
					})

					It("should wait if the replacement is not due", func() {
						setFailureAge(fdbv1beta2.MissingProcesses, 6*time.Minute)
						expectWait()
					})

					It("should replace the process group if the replacement is due", func() {
						setFailureAge(fdbv1beta2.MissingProcesses, 3*time.Hour)
						initialCount := len(cluster.Status.ProcessGroups)
						failedProcessGroupID := processGroup.ProcessGroupID
						_, err := reconcileCluster(cluster)
						Expect(err).NotTo(HaveOccurred())
						_, err = reloadCluster(cluster)
						Expect(err).NotTo(HaveOccurred())
						Expect(cluster.Status.ProcessGroups).To(HaveLen(initialCount))
						for _, current := range cluster.Status.ProcessGroups {
							Expect(current.ProcessGroupID).NotTo(Equal(failedProcessGroupID))
						}
					})
				})
			},
		)

		When("the running version has no recovery state in the status", func() {
			BeforeEach(func() {
				cluster.Status.RunningVersion = fdbv1beta2.Versions.MinimumVersion.String()
				Expect(k8sClient.Status().Update(context.TODO(), cluster)).To(Succeed())
				adminClient.SecondsSinceLastRecovered = new(0.0)
			})

			It("should not wait", func() {
				_, err := reconcileCluster(cluster)
				Expect(err).NotTo(HaveOccurred())
				Expect(getConfigMapData()).NotTo(Equal(runningData))
			})
		})

		When("the database is not configured", func() {
			BeforeEach(func() {
				cluster.Status.Configured = false
			})

			It("should not wait", func() {
				Expect(cluster.IsBeingUpgraded()).To(BeTrue())
				Expect(checkClientCompatibility{}.reconcile(
					context.TODO(),
					clusterReconciler,
					cluster,
					&fdbv1beta2.FoundationDBStatus{},
					globalControllerLogger,
				)).To(BeNil())
			})
		})
	})

	When("checking if a repair is overdue", func() {
		var cluster *fdbv1beta2.FoundationDBCluster
		var processGroup *fdbv1beta2.ProcessGroupStatus

		BeforeEach(func() {
			cluster = internal.CreateDefaultCluster()
			processGroup = &fdbv1beta2.ProcessGroupStatus{ProcessGroupID: "storage-1"}
			cluster.Status.ProcessGroups = []*fdbv1beta2.ProcessGroupStatus{processGroup}
		})

		It("should be overdue if the process group is marked for removal", func() {
			Expect(isRepairOverdue(cluster)).To(BeFalse())
			processGroup.MarkForRemoval()
			Expect(isRepairOverdue(cluster)).To(BeTrue())
		})

		DescribeTable("should use the time until the repair of the condition",
			func(
				condition fdbv1beta2.ProcessGroupConditionType,
				age time.Duration,
				replacements fdbv1beta2.AutomaticReplacementOptions,
				expected bool,
			) {
				cluster.Spec.AutomationOptions.Replacements = replacements
				processGroup.UpdateCondition(condition, true)
				processGroup.UpdateConditionTime(condition, time.Now().Add(-age).Unix())
				Expect(isRepairOverdue(cluster)).To(Equal(expected))
			},
			Entry("a failing Pod for 4 minutes",
				fdbv1beta2.PodFailing, 4*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{}, false),
			Entry("a failing Pod for 6 minutes",
				fdbv1beta2.PodFailing, 6*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{}, true),
			Entry("a missing Pod for 6 minutes",
				fdbv1beta2.MissingPod, 6*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{}, true),
			Entry("a missing PVC for 6 minutes",
				fdbv1beta2.MissingPVC, 6*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{}, true),
			Entry("a missing service for 6 minutes",
				fdbv1beta2.MissingService, 6*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{}, true),
			Entry("a missing Pod for 6 minutes without automatic replacements",
				fdbv1beta2.MissingPod, 6*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{Enabled: new(false)}, true),
			Entry(
				"a missing process for less than the failure detection time",
				fdbv1beta2.MissingProcesses,
				59*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{
					FailureDetectionTimeSeconds: new(3600),
				},
				false,
			),
			Entry(
				"a missing process for more than the failure detection time",
				fdbv1beta2.MissingProcesses,
				61*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{
					FailureDetectionTimeSeconds: new(3600),
				},
				true,
			),
			Entry(
				"a tainted node for less than the taint replacement time",
				fdbv1beta2.NodeTaintReplacing,
				19*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{
					TaintReplacementTimeSeconds: new(1200),
				},
				false,
			),
			Entry(
				"a tainted node for more than the taint replacement time",
				fdbv1beta2.NodeTaintReplacing,
				21*time.Minute,
				fdbv1beta2.AutomaticReplacementOptions{
					TaintReplacementTimeSeconds: new(1200),
				},
				true,
			),
			Entry("a missing process without automatic replacements",
				fdbv1beta2.MissingProcesses, 3*time.Hour,
				fdbv1beta2.AutomaticReplacementOptions{Enabled: new(false)}, false),
			Entry("a missing process with 0 concurrent replacements",
				fdbv1beta2.MissingProcesses, 3*time.Hour,
				fdbv1beta2.AutomaticReplacementOptions{MaxConcurrentReplacements: new(0)}, false),
		)
	})
})
