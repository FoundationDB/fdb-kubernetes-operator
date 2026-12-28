/*
 * fix_coordinator_ips_test.go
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

package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net/url"

	"k8s.io/cli-runtime/pkg/genericiooptions"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	kubeHelper "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/kubernetes"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

var _ = Describe("[plugin] fix-coordinator-ips command", func() {
	When("updating the connection string", func() {
		type testCase struct {
			Context                  string
			ExpectedConnectionString string
			ExpectedError            string
			AddressUpdates           map[fdbv1beta2.ProcessGroupID]string
		}

		BeforeEach(func() {
			cluster = &fdbv1beta2.FoundationDBCluster{
				Name:      clusterName,
				Namespace: namespace,
				Spec: fdbv1beta2.FoundationDBClusterSpec{
					ProcessCounts: fdbv1beta2.ProcessCounts{
						Storage: 1,
					},
				},
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ConnectionString: "test:asdfkjh@127.0.0.1:4501,127.0.0.2:4501,127.0.0.3:4501",
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{ProcessGroupID: "storage-1", Addresses: []string{"127.0.0.1"}},
						{ProcessGroupID: "storage-2", Addresses: []string{"127.0.0.2"}},
						{ProcessGroupID: "storage-3", Addresses: []string{"127.0.0.3"}},
						{ProcessGroupID: "storage-4", Addresses: []string{"127.0.0.4"}},
						{ProcessGroupID: "storage-5", Addresses: []string{"127.0.0.5"}},
					},
				},
			}
		})

		DescribeTable("should execute the provided command",
			func(input testCase) {
				for processGroupID, address := range input.AddressUpdates {
					for _, processGroup := range cluster.Status.ProcessGroups {
						if processGroup.ProcessGroupID == processGroupID {
							if address == "" {
								processGroup.Addresses = nil
							} else {
								processGroup.Addresses = append(processGroup.Addresses, address)
							}
						}
					}
				}

				// We use these buffers to check the input/output
				outBuffer := bytes.Buffer{}
				errBuffer := bytes.Buffer{}
				inBuffer := bytes.Buffer{}

				rootCmd := NewRootCmd(
					genericiooptions.IOStreams{In: &inBuffer, Out: &outBuffer, ErrOut: &errBuffer},
					&MockVersionChecker{},
				)
				err := updateIPsInConnectionString(rootCmd, cluster, k8sClient)

				if input.ExpectedError != "" {
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(Equal(input.ExpectedError))
				} else {
					Expect(err).NotTo(HaveOccurred())
					Expect(
						cluster.Status.ConnectionString,
					).To(Equal(input.ExpectedConnectionString))
				}
			},
			Entry("healthy cluster",
				testCase{
					ExpectedConnectionString: "test:asdfkjh@127.0.0.1:4501,127.0.0.2:4501,127.0.0.3:4501",
				},
			),
			Entry("updated address",
				testCase{
					AddressUpdates: map[fdbv1beta2.ProcessGroupID]string{
						"storage-1": "127.0.1.1",
						"storage-2": "127.0.1.2",
						"storage-5": "127.0.1.5",
					},
					ExpectedConnectionString: "test:asdfkjh@127.0.1.1:4501,127.0.1.2:4501,127.0.0.3:4501",
				},
			),
			Entry("IP address with no process group",
				testCase{
					AddressUpdates: map[fdbv1beta2.ProcessGroupID]string{
						"storage-1": "",
					},
					ExpectedConnectionString: "test:asdfkjh@127.0.0.1:4501,127.0.0.2:4501,127.0.0.3:4501",
				},
			),
		)

		When("the process groups have more than one address", func() {
			// updateIPs runs the update and returns the coordinators of the new connection string.
			updateIPs := func() []string {
				rootCmd := NewRootCmd(
					genericiooptions.IOStreams{
						In:     &bytes.Buffer{},
						Out:    &bytes.Buffer{},
						ErrOut: &bytes.Buffer{},
					},
					&MockVersionChecker{},
				)
				Expect(updateIPsInConnectionString(rootCmd, cluster, k8sClient)).To(Succeed())
				connectionString, err := fdbv1beta2.ParseConnectionString(
					cluster.Status.ConnectionString,
				)
				Expect(err).NotTo(HaveOccurred())

				return connectionString.Coordinators
			}

			It("should update a coordinator that has not the first address", func() {
				cluster.Status.ProcessGroups[0].Addresses = []string{
					"127.0.2.1",
					"127.0.0.1",
					"127.0.1.1",
				}
				Expect(updateIPs()).To(Equal([]string{
					"127.0.1.1:4501",
					"127.0.0.2:4501",
					"127.0.0.3:4501",
				}))
			})

			It("should prefer the process group that had the address first", func() {
				cluster.Status.ProcessGroups[0].Addresses = []string{"127.0.0.1", "127.0.0.2"}
				cluster.Status.ProcessGroups[1].Addresses = []string{"127.0.0.2", "127.0.0.1"}
				Expect(updateIPs()).To(Equal([]string{
					"127.0.0.2:4501",
					"127.0.0.1:4501",
					"127.0.0.3:4501",
				}))
			})

			It("should not take a process group that got the address later", func() {
				cluster.Status.ProcessGroups[0].Addresses = []string{"127.0.0.1", "127.0.1.1"}
				cluster.Status.ProcessGroups[4].Addresses = []string{"127.0.0.5", "127.0.0.1"}
				Expect(updateIPs()).To(Equal([]string{
					"127.0.1.1:4501",
					"127.0.0.2:4501",
					"127.0.0.3:4501",
				}))
				Expect(cluster.Status.ProcessGroups[0].Addresses).To(Equal([]string{"127.0.1.1"}))
			})
		})

		DescribeTable(
			"should return an error if the addresses don't tell which process group has the coordinator",
			func(first []string, last []string, markedForRemoval int) {
				cluster.Status.ProcessGroups[0].Addresses = first
				cluster.Status.ProcessGroups[4].Addresses = last
				if markedForRemoval >= 0 {
					cluster.Status.ProcessGroups[markedForRemoval].MarkForRemoval()
				}
				before := cluster.DeepCopy()
				rootCmd := NewRootCmd(
					genericiooptions.IOStreams{
						In:     &bytes.Buffer{},
						Out:    &bytes.Buffer{},
						ErrOut: &bytes.Buffer{},
					},
					&MockVersionChecker{},
				)
				Expect(
					updateIPsInConnectionString(rootCmd, cluster, k8sClient),
				).To(MatchError("the coordinator address 127.0.0.1 belongs to more than one process group: storage-1, storage-5, the connection string will not be updated. Remove the address in the status of the cluster (kubectl edit --subresource=status) from the process groups that don't have this coordinator, then run the command again"))
				Expect(cluster).To(Equal(before))
			},
			Entry("both have it as the first address",
				[]string{"127.0.0.1", "127.0.1.1"}, []string{"127.0.0.1"}, -1),
			Entry("both got it later",
				[]string{"127.0.1.1", "127.0.0.1"}, []string{"127.0.0.5", "127.0.0.1"}, -1),
			Entry("the one that got it later is marked for removal",
				[]string{"127.0.0.1"}, []string{"127.0.0.5", "127.0.0.1"}, 4),
			Entry("the one that had it first is marked for removal",
				[]string{"127.0.0.1"}, []string{"127.0.0.5", "127.0.0.1"}, 0),
		)

		When("the Pod of a coordinator has no address of its IP family", func() {
			BeforeEach(func() {
				pod := &corev1.Pod{
					Name:      cluster.Status.ProcessGroups[0].GetPodName(cluster),
					Namespace: namespace,
					Labels:    cluster.GetMatchLabels(),
					Annotations: map[string]string{
						fdbv1beta2.IPFamilyAnnotation: "4",
					},
				}
				Expect(k8sClient.Create(context.TODO(), pod)).To(Succeed())
				pod.Status.PodIP = "::1"
				pod.Status.PodIPs = []corev1.PodIP{{IP: "::1"}}
				Expect(k8sClient.Status().Update(context.TODO(), pod)).To(Succeed())
			})

			It("should keep the address of the coordinator", func() {
				rootCmd := NewRootCmd(
					genericiooptions.IOStreams{
						In:     &bytes.Buffer{},
						Out:    &bytes.Buffer{},
						ErrOut: &bytes.Buffer{},
					},
					&MockVersionChecker{},
				)
				connectionString := cluster.Status.ConnectionString
				Expect(updateIPsInConnectionString(rootCmd, cluster, k8sClient)).To(Succeed())
				Expect(cluster.Status.ConnectionString).To(Equal(connectionString))
			})
		})

		When("the Pod of a coordinator has a new address", func() {
			// connectionStrings has the connection string of the cluster status for each restart of the processes in a Pod.
			var connectionStrings []string

			// createPod creates the Pod of the process group with that index.
			createPod := func(index int) {
				Expect(k8sClient.Create(context.TODO(), &corev1.Pod{
					Name:      cluster.Status.ProcessGroups[index].GetPodName(cluster),
					Namespace: namespace,
					Labels:    cluster.GetMatchLabels(),
				})).To(Succeed())
			}

			// deletePod deletes the Pod of the process group with that index.
			deletePod := func(index int) {
				Expect(k8sClient.Delete(context.TODO(), &corev1.Pod{
					Name:      cluster.Status.ProcessGroups[index].GetPodName(cluster),
					Namespace: namespace,
				})).To(Succeed())
			}

			// setPodIP sets the address of the Pod of the process group with that index. It is empty if the Pod has none yet.
			setPodIP := func(index int, ip string) {
				pod := &corev1.Pod{}
				Expect(k8sClient.Get(
					context.TODO(),
					client.ObjectKey{
						Name:      cluster.Status.ProcessGroups[index].GetPodName(cluster),
						Namespace: namespace,
					},
					pod,
				)).To(Succeed())
				pod.Status.PodIP = ip
				pod.Status.PodIPs = nil
				if ip != "" {
					pod.Status.PodIPs = []corev1.PodIP{{IP: ip}}
				}
				Expect(k8sClient.Status().Update(context.TODO(), pod)).To(Succeed())
			}

			load := func() *fdbv1beta2.FoundationDBCluster {
				loaded, err := loadCluster(k8sClient, namespace, clusterName)
				Expect(err).NotTo(HaveOccurred())

				return loaded
			}

			// setStatus sets the connection string, and the addresses of the process groups with those indexes.
			setStatus := func(connectionString string, addresses map[int][]string) {
				updated := load()
				updated.Status.ConnectionString = connectionString
				for index, processGroupAddresses := range addresses {
					updated.Status.ProcessGroups[index].Addresses = processGroupAddresses
				}
				Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())
			}

			runWithClient := func(kubeClient client.Client, cluster *fdbv1beta2.FoundationDBCluster, dryRun bool) error {
				rootCmd := NewRootCmd(
					genericiooptions.IOStreams{
						In:     &bytes.Buffer{},
						Out:    &bytes.Buffer{},
						ErrOut: &bytes.Buffer{},
					},
					&MockVersionChecker{},
				)
				rootCmd.SetContext(context.TODO())

				return runFixCoordinatorIPs(rootCmd, kubeClient, cluster, &rest.Config{}, dryRun)
			}

			run := func(cluster *fdbv1beta2.FoundationDBCluster, dryRun bool) error {
				return runWithClient(k8sClient, cluster, dryRun)
			}

			BeforeEach(func() {
				cluster.Spec.Version = fdbv1beta2.Versions.Default.String()
				createPod(0)
				setPodIP(0, "127.0.1.1")

				connectionStrings = nil
				newExecutor := kubeHelper.NewSPDYExecutor
				DeferCleanup(func() {
					kubeHelper.NewSPDYExecutor = newExecutor
				})
				kubeHelper.NewSPDYExecutor = func(config *rest.Config, method string, requestURL *url.URL) (remotecommand.Executor, error) {
					connectionStrings = append(connectionStrings, load().Status.ConnectionString)
					return newExecutor(config, method, requestURL)
				}
			})

			It("should update the status before the processes are restarted", func() {
				Expect(run(load(), false)).To(Succeed())
				Expect(connectionStrings).To(Equal([]string{
					"test:asdfkjh@127.0.1.1:4501,127.0.0.2:4501,127.0.0.3:4501",
				}))
			})

			It("should find the process group again after the next address", func() {
				Expect(run(load(), false)).To(Succeed())
				updated := load()
				Expect(
					updated.Status.ConnectionString,
				).To(Equal("test:asdfkjh@127.0.1.1:4501,127.0.0.2:4501,127.0.0.3:4501"))
				Expect(
					updated.Status.ProcessGroups[0].Addresses,
				).To(Equal([]string{"127.0.1.1"}))

				setPodIP(0, "127.0.2.1")
				Expect(run(load(), false)).To(Succeed())
				Expect(
					load().Status.ConnectionString,
				).To(Equal("test:asdfkjh@127.0.2.1:4501,127.0.0.2:4501,127.0.0.3:4501"))
			})

			It(
				"should find both process groups again if one got the old address of the other",
				func() {
					createPod(1)
					setPodIP(1, "127.0.1.2")
					setPodIP(0, "127.0.0.2")
					Expect(run(load(), false)).To(Succeed())
					Expect(
						load().Status.ConnectionString,
					).To(Equal("test:asdfkjh@127.0.0.2:4501,127.0.1.2:4501,127.0.0.3:4501"))

					setPodIP(0, "127.0.2.1")
					Expect(run(load(), false)).To(Succeed())
					Expect(
						load().Status.ConnectionString,
					).To(Equal("test:asdfkjh@127.0.2.1:4501,127.0.1.2:4501,127.0.0.3:4501"))
				},
			)

			It(
				"should find the process group again if it got the old address of another Pod",
				func() {
					createPod(3)
					setPodIP(3, "127.0.1.4")
					setPodIP(0, "127.0.0.4")
					for range 2 {
						Expect(run(load(), false)).To(Succeed())
						updated := load()
						Expect(
							updated.Status.ConnectionString,
						).To(Equal("test:asdfkjh@127.0.0.4:4501,127.0.0.2:4501,127.0.0.3:4501"))
						Expect(
							updated.Status.ProcessGroups[0].Addresses,
						).To(Equal([]string{"127.0.0.4"}))
						Expect(
							updated.Status.ProcessGroups[3].Addresses,
						).To(Equal([]string{"127.0.1.4"}))
					}

					setPodIP(0, "127.0.2.1")
					Expect(run(load(), false)).To(Succeed())
					Expect(
						load().Status.ConnectionString,
					).To(Equal("test:asdfkjh@127.0.2.1:4501,127.0.0.2:4501,127.0.0.3:4501"))
				},
			)

			It(
				"should return an error if the process group that had the address before has no Pod",
				func() {
					setPodIP(0, "127.0.0.4")
					Expect(run(load(), false)).To(Succeed())
					updated := load()
					Expect(
						updated.Status.ConnectionString,
					).To(Equal("test:asdfkjh@127.0.0.4:4501,127.0.0.2:4501,127.0.0.3:4501"))
					// Without an address the operator could replace the process group without an exclusion.
					Expect(
						updated.Status.ProcessGroups[3].Addresses,
					).To(Equal([]string{"127.0.0.4"}))

					Expect(
						run(load(), false),
					).To(MatchError(ContainSubstring("belongs to more than one process group: storage-1, storage-4")))
					Expect(load()).To(Equal(updated))
				},
			)

			It("should keep the address of another process group if its Pod has none yet", func() {
				createPod(3)
				setPodIP(3, "")
				setPodIP(0, "127.0.0.4")
				Expect(run(load(), false)).To(Succeed())
				updated := load()
				Expect(
					updated.Status.ConnectionString,
				).To(Equal("test:asdfkjh@127.0.0.4:4501,127.0.0.2:4501,127.0.0.3:4501"))
				Expect(
					updated.Status.ProcessGroups[3].Addresses,
				).To(Equal([]string{"127.0.0.4"}))
			})

			It(
				"should find the process group again if it has no Pod and its last address was of another one",
				func() {
					createPod(3)
					setPodIP(3, "127.0.1.4")
					updated := load()
					updated.Status.ProcessGroups[0].Addresses = []string{"127.0.0.1", "127.0.0.4"}
					Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())
					deletePod(0)

					for range 2 {
						Expect(run(load(), false)).To(Succeed())
						updated = load()
						Expect(
							updated.Status.ConnectionString,
						).To(Equal("test:asdfkjh@127.0.0.4:4501,127.0.0.2:4501,127.0.0.3:4501"))
						Expect(
							updated.Status.ProcessGroups[0].Addresses,
						).To(Equal([]string{"127.0.0.4"}))
						Expect(
							updated.Status.ProcessGroups[3].Addresses,
						).To(Equal([]string{"127.0.1.4"}))
					}
				},
			)

			It(
				"should keep the address of another process group that is marked for removal",
				func() {
					createPod(3)
					setPodIP(3, "127.0.1.4")
					setPodIP(0, "127.0.0.4")
					updated := load()
					updated.Status.ProcessGroups[3].MarkForRemoval()
					Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())

					Expect(run(load(), false)).To(Succeed())
					Expect(
						load().Status.ProcessGroups[3].Addresses,
					).To(Equal([]string{"127.0.0.4"}))
				},
			)

			It("should keep the old addresses if the process group is marked for removal", func() {
				updated := load()
				updated.Status.ProcessGroups[0].MarkForRemoval()
				Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())

				Expect(run(load(), false)).To(Succeed())
				Expect(
					load().Status.ProcessGroups[0].Addresses,
				).To(Equal([]string{"127.0.0.1", "127.0.1.1"}))

				setPodIP(0, "127.0.2.1")
				Expect(run(load(), false)).To(Succeed())
				Expect(
					load().Status.ConnectionString,
				).To(Equal("test:asdfkjh@127.0.2.1:4501,127.0.0.2:4501,127.0.0.3:4501"))

				// The present address is the last one, also if the Pod had it before.
				setPodIP(0, "127.0.0.1")
				Expect(run(load(), false)).To(Succeed())
				Expect(
					load().Status.ProcessGroups[0].Addresses,
				).To(Equal([]string{"127.0.1.1", "127.0.2.1", "127.0.0.1"}))
			})

			It("should not update the cluster in a dry run", func() {
				before := load()
				Expect(run(load(), true)).To(Succeed())
				Expect(load()).To(Equal(before))
				Expect(connectionStrings).To(BeEmpty())
			})

			It("should return an error if two coordinators get the same address", func() {
				setPodIP(0, "127.0.0.2")
				before := load()
				Expect(
					run(load(), false),
				).To(MatchError("the coordinators 127.0.0.1:4501 of storage-1 and 127.0.0.2:4501 of storage-2 would get the same address 127.0.0.2, the connection string will not be updated"))
				Expect(load()).To(Equal(before))
				Expect(connectionStrings).To(BeEmpty())
			})

			It(
				"should return an error if the Pod of the other coordinator has no address yet",
				func() {
					createPod(1)
					setPodIP(1, "")
					setPodIP(0, "127.0.0.2")
					before := load()
					Expect(
						run(load(), false),
					).To(MatchError("the coordinators 127.0.0.1:4501 of storage-1 and 127.0.0.2:4501 of storage-2 would get the same address 127.0.0.2, the connection string will not be updated"))
					Expect(load()).To(Equal(before))
					Expect(connectionStrings).To(BeEmpty())
				},
			)

			DescribeTable(
				"should return an error if two coordinators get the same address with different ports",
				func(address string, processGroup string) {
					updated := load()
					updated.Status.ConnectionString = fmt.Sprintf(
						"test:asdfkjh@127.0.0.1:4501,%s:4503,127.0.0.3:4501",
						address,
					)
					Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())
					setPodIP(0, address)
					before := load()
					Expect(run(load(), false)).To(MatchError(fmt.Sprintf(
						"the coordinators 127.0.0.1:4501 of storage-1 and %[1]s:4503 of %[2]s would get the same address %[1]s, the connection string will not be updated",
						address,
						processGroup,
					)))
					Expect(load()).To(Equal(before))
					Expect(connectionStrings).To(BeEmpty())
				},
				Entry("the other one has no Pod", "127.0.0.2", "storage-2"),
				Entry(
					"the other one has no process group",
					"127.0.0.9",
					"an unknown process group",
				),
			)

			It("should keep two coordinators of one Pod together", func() {
				updated := load()
				updated.Status.ConnectionString = "test:asdfkjh@127.0.0.1:4501,127.0.0.1:4503,127.0.0.3:4501"
				Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())
				for _, address := range []string{"127.0.1.1", "127.0.2.1"} {
					setPodIP(0, address)
					Expect(run(load(), false)).To(Succeed())
					Expect(load().Status.ConnectionString).To(Equal(
						fmt.Sprintf("test:asdfkjh@%[1]s:4501,%[1]s:4503,127.0.0.3:4501", address),
					))
				}
			})

			It(
				"should keep two coordinators of one Pod together if only one of them has moved",
				func() {
					setStatus(
						"test:asdfkjh@127.0.0.1:4501,127.0.0.4:4503,127.0.0.3:4501",
						map[int][]string{0: {"127.0.0.1", "127.0.0.4"}, 3: {"127.0.1.4"}},
					)
					Expect(run(load(), false)).To(Succeed())
					Expect(
						load().Status.ConnectionString,
					).To(Equal("test:asdfkjh@127.0.1.1:4501,127.0.1.1:4503,127.0.0.3:4501"))
				},
			)

			It("should keep DNS names, also two processes of one Pod", func() {
				connectionString := "test:asdfkjh@storage-1.test.svc:4501,storage-1.test.svc:4503,storage-3.test.svc:4501"
				setStatus(connectionString, nil)
				Expect(run(load(), false)).To(Succeed())
				Expect(load().Status.ConnectionString).To(Equal(connectionString))
			})

			DescribeTable(
				"should return an error if the connection string has the same coordinator twice",
				func(coordinators string, port int) {
					setStatus("test:asdfkjh@"+coordinators, nil)
					before := load()
					Expect(run(load(), false)).To(MatchError(fmt.Sprintf(
						"the coordinators 127.0.0.1:%[1]d of storage-1 and 127.0.0.1:%[1]d of storage-1 would get the same address 127.0.1.1, the connection string will not be updated",
						port,
					)))
					Expect(load()).To(Equal(before))
					Expect(connectionStrings).To(BeEmpty())
				},
				Entry(
					"the first and the second one",
					"127.0.0.1:4501,127.0.0.1:4501,127.0.0.3:4501",
					4501,
				),
				Entry(
					"the second and the third one",
					"127.0.0.1:4501,127.0.0.1:4503,127.0.0.1:4503",
					4503,
				),
			)

			DescribeTable(
				"should not take an address that another Pod has now if the coordinator has no Pod",
				func(addresses []string, otherAddresses []string) {
					setStatus(
						cluster.Status.ConnectionString,
						map[int][]string{0: addresses, 3: otherAddresses},
					)
					deletePod(0)
					createPod(1)
					setPodIP(1, "127.0.1.2")
					createPod(3)
					setPodIP(3, otherAddresses[1])
					for range 2 {
						Expect(run(load(), false)).To(Succeed())
						updated := load()
						Expect(
							updated.Status.ConnectionString,
						).To(Equal("test:asdfkjh@127.0.0.1:4501,127.0.1.2:4501,127.0.0.3:4501"))
						Expect(updated.Status.ProcessGroups[0].Addresses).To(Equal(addresses))
						Expect(updated.Status.ProcessGroups[3].Addresses).To(Equal(otherAddresses))
					}
				},
				Entry("the one in the connection string",
					[]string{"127.0.0.1"}, []string{"127.0.1.4", "127.0.0.1"}),
				Entry("the last one of its process group",
					[]string{"127.0.0.1", "127.0.0.4"}, []string{"127.0.1.4", "127.0.0.4"}),
			)

			DescribeTable(
				"should not take an address that the Pod of another coordinator has now if the coordinator has no Pod",
				func(connectionString string, expected string) {
					setStatus(connectionString, map[int][]string{1: {"127.0.0.2", "127.0.1.1"}})
					for range 2 {
						Expect(run(load(), false)).To(Succeed())
						updated := load()
						Expect(updated.Status.ConnectionString).To(Equal(expected))
						Expect(
							updated.Status.ProcessGroups[0].Addresses,
						).To(Equal([]string{"127.0.1.1"}))
						Expect(
							updated.Status.ProcessGroups[1].Addresses,
						).To(Equal([]string{"127.0.0.2"}))
					}
				},
				Entry("the one without a Pod is the second one",
					"test:asdfkjh@127.0.0.1:4501,127.0.0.2:4501,127.0.0.3:4501",
					"test:asdfkjh@127.0.1.1:4501,127.0.0.2:4501,127.0.0.3:4501"),
				Entry("the one without a Pod is the first one",
					"test:asdfkjh@127.0.0.2:4501,127.0.0.1:4501,127.0.0.3:4501",
					"test:asdfkjh@127.0.0.2:4501,127.0.1.1:4501,127.0.0.3:4501"),
			)

			It("should return an error if the Pods can't be read", func() {
				setStatus("test:asdfkjh@127.0.0.1:4501,127.0.0.1:4503,127.0.0.3:4501", nil)
				before := load()

				// Only the first read fails, whether it is for one Pod or for all.
				var failed bool
				readPods := func(isPods bool) error {
					if !isPods || failed {
						return nil
					}

					failed = true
					return k8serrors.NewServiceUnavailable("try again later")
				}
				kubeClient := interceptor.NewClient(k8sClient, interceptor.Funcs{
					Get: func(ctx context.Context, kubeClient client.WithWatch, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
						_, isPod := object.(*corev1.Pod)
						if err := readPods(isPod); err != nil {
							return err
						}

						return kubeClient.Get(ctx, key, object, options...)
					},
					List: func(ctx context.Context, kubeClient client.WithWatch, list client.ObjectList, options ...client.ListOption) error {
						_, isPodList := list.(*corev1.PodList)
						if err := readPods(isPodList); err != nil {
							return err
						}

						return kubeClient.List(ctx, list, options...)
					},
				})
				Expect(
					k8serrors.IsServiceUnavailable(runWithClient(kubeClient, load(), false)),
				).To(BeTrue())
				Expect(load()).To(Equal(before))
				Expect(connectionStrings).To(BeEmpty())

				Expect(runWithClient(kubeClient, load(), false)).To(Succeed())
				Expect(
					load().Status.ConnectionString,
				).To(Equal("test:asdfkjh@127.0.1.1:4501,127.0.1.1:4503,127.0.0.3:4501"))
			})

			It("should not revert an update of the operator", func() {
				old := load()
				updated := load()
				updated.Status.ProcessGroups = append(
					updated.Status.ProcessGroups,
					&fdbv1beta2.ProcessGroupStatus{ProcessGroupID: "storage-6"},
				)
				Expect(k8sClient.Status().Update(context.TODO(), updated)).To(Succeed())
				before := load()
				configMap, err := internal.GetConfigMap(before)
				Expect(err).NotTo(HaveOccurred())
				Expect(k8sClient.Create(context.TODO(), configMap)).To(Succeed())

				Expect(k8serrors.IsConflict(run(old, false))).To(BeTrue())
				Expect(load()).To(Equal(before))
				Expect(
					k8sClient.Get(
						context.TODO(),
						client.ObjectKeyFromObject(configMap),
						configMap,
					),
				).To(Succeed())
				Expect(
					configMap.Data,
				).To(HaveKeyWithValue(fdbv1beta2.ClusterFileKey, before.Status.ConnectionString))
				Expect(connectionStrings).To(BeEmpty())
			})
		})
	})
})
