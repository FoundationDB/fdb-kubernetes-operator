/*
 * operator_test.go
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

package operator

/*
This test suite includes functional tests to ensure normal operational tasks are working fine.
Those tests include replacements of healthy or fault Pods and setting different configurations.

The assumption is that every test case reverts the changes that were done on the cluster.
In order to improve the test speed we only create one FoundationDB cluster initially.
This cluster will be used for all tests.
*/

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"k8s.io/utils/ptr"

	"github.com/apple/foundationdb/fdbkubernetesmonitor/api"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	chaosmesh "github.com/FoundationDB/fdb-kubernetes-operator/v2/e2e/chaos-mesh/api/v1alpha1"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/e2e/fixtures"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbstatus"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrlClient "sigs.k8s.io/controller-runtime/pkg/client"
)

var (
	factory               *fixtures.Factory
	fdbCluster            *fixtures.FdbCluster
	testOptions           *fixtures.FactoryOptions
	scheduleInjectPodKill *fixtures.ChaosMeshExperiment
)

func init() {
	testOptions = fixtures.InitFlags()
}

var _ = BeforeSuite(func(ctx SpecContext) {
	factory = fixtures.CreateFactory(testOptions)
	fdbCluster = factory.CreateFdbCluster(ctx,
		fixtures.DefaultClusterConfig(false),
	)

	// Make sure that the test suite is able to fetch logs from Pods.
	operatorPod := factory.RandomPickOnePod(
		factory.GetOperatorPods(ctx, fdbCluster.Namespace()).Items,
	)
	Expect(
		factory.GetLogsForPod(ctx, &operatorPod, "manager", nil),
	).NotTo(BeEmpty())

	// Load some data async into the cluster. We will only block as long as the Job is created.
	factory.CreateDataLoaderIfAbsent(ctx, fdbCluster)

	// In order to test the robustness of the operator we try to kill the operator Pods every minute.
	if factory.ChaosTestsEnabled() {
		scheduleInjectPodKill = factory.ScheduleInjectPodKillWithName(ctx,
			fixtures.GetOperatorSelector(fdbCluster.Namespace()),
			"*/2 * * * *",
			chaosmesh.OneMode,
			fdbCluster.Namespace()+"-"+fdbCluster.Name(),
		)
	}
})

var _ = AfterSuite(func(ctx SpecContext) {
	if CurrentSpecReport().Failed() {
		log.Printf("failed due to %s", CurrentSpecReport().FailureMessage())
	}
	factory.Shutdown(ctx)
})

var _ = Describe("Operator", Label("e2e", "pr"), func() {
	var availabilityCheck bool

	AfterEach(func(ctx SpecContext) {
		// Reset availabilityCheck if a test case removes this check.
		availabilityCheck = true
		if CurrentSpecReport().Failed() {
			factory.DumpState(ctx, fdbCluster)
		}
		Expect(fdbCluster.WaitForReconciliation(ctx)).ToNot(HaveOccurred())
		factory.StopInvariantCheck()
		// Make sure all data is present in the cluster
		fdbCluster.EnsureTeamTrackersAreHealthy(ctx)
		fdbCluster.EnsureTeamTrackersHaveMinReplicas(ctx)
	})

	JustBeforeEach(func() {
		if availabilityCheck {
			Expect(fdbCluster.InvariantClusterStatusAvailable()).To(Succeed())
		}
	})

	PWhen("nodes in the cluster are tainted", func() {
		taintKeyMaintenance := "maintenance"
		taintKeyMaintenanceDuration := int64(2)
		taintKeyStar := "*"
		taintKeyStarDuration := int64(5)
		var initialPods *corev1.PodList
		var taintedNode *corev1.Node
		var taintedNodes []*corev1.Node
		historyTaintedNodes := make(map[string]fdbv1beta2.None)
		numNodesTainted := 2 // TODO: Change to higher number 5
		ensurePodIsDeletedTimeoutMinutes := 20

		BeforeEach(func(ctx SpecContext) {
			// Cleanup tainted nodes in case previous test fails which will leave tainted nodes behind
			for nodeName := range historyTaintedNodes {
				log.Printf("BeforeEach Reset node as untainted:%s\n", nodeName)
				node := fdbCluster.GetNode(ctx, nodeName)
				node.Spec.Taints = []corev1.Taint{}
				fdbCluster.UpdateNode(ctx, node)
			}

			initialPods = fdbCluster.GetStatelessPods(ctx)

			// Setup cluster's taint config and wait for long enough
			fdbCluster.SetClusterTaintConfig(ctx, []fdbv1beta2.TaintReplacementOption{
				{
					Key:               &taintKeyMaintenance,
					DurationInSeconds: &taintKeyMaintenanceDuration,
				},
			}, new(1))

			Expect(
				len(
					fdbCluster.GetCluster(
						ctx,
					).Spec.AutomationOptions.Replacements.TaintReplacementOptions,
				),
			).To(BeNumerically(">=", 1))

			Expect(*fdbCluster.GetAutomationOptions().Replacements.Enabled).To(BeTrue())
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
			// Reset taint related options to default value in e2e test
			fdbCluster.SetClusterTaintConfig(ctx,
				[]fdbv1beta2.TaintReplacementOption{},
				new(150),
			)
			// untaint the nodes
			log.Printf("AfterEach Cleanup: Untaint the single node:%s\n", taintedNode.Name)
			historyTaintedNodes[taintedNode.Name] = fdbv1beta2.None{}
			taintedNode = fdbCluster.GetNode(ctx, taintedNode.Name)
			taintedNode.Spec.Taints = []corev1.Taint{}
			fdbCluster.UpdateNode(ctx, taintedNode)
			for i, node := range taintedNodes {
				historyTaintedNodes[node.Name] = fdbv1beta2.None{}
				log.Printf("Cleanup: Untaint the %dth node:%s\n", i, node.Name)
				node = fdbCluster.GetNode(ctx, node.Name)
				node.Spec.Taints = []corev1.Taint{}
				fdbCluster.UpdateNode(ctx, node)
			}
			taintedNodes = []*corev1.Node{}
		})

		When("cluster enables taint feature on focused maintenance taint key", func() {
			It("should remove the targeted Pod whose Node is tainted", func(ctx SpecContext) {
				replacedPod := factory.RandomPickOnePod(initialPods.Items)
				// Taint replacePod's node
				taintedNode = fdbCluster.GetNode(ctx, replacedPod.Spec.NodeName)
				taintedNode.Spec.Taints = []corev1.Taint{
					{
						Key:    taintKeyMaintenance,
						Value:  "rack_maintenance",
						Effect: corev1.TaintEffectPreferNoSchedule,
						TimeAdded: &metav1.Time{
							Time: time.Now().
								Add(-time.Second * time.Duration(taintKeyMaintenanceDuration+1)),
						},
					},
				}
				log.Printf(
					"Taint node: Pod name:%s Node name:%s Node taints:%+v TaintTime:%+v Now:%+v\n",
					replacedPod.Name,
					taintedNode.Name,
					taintedNode.Spec.Taints,
					taintedNode.Spec.Taints[0].TimeAdded.Time,
					time.Now(),
				)
				fdbCluster.UpdateNode(ctx, taintedNode)

				err := fdbCluster.WaitForReconciliation(ctx)
				Expect(err).NotTo(HaveOccurred())

				fdbCluster.EnsurePodIsDeletedWithCustomTimeout(
					ctx,
					replacedPod.Name,
					ensurePodIsDeletedTimeoutMinutes,
				)
			})

			It("should remove all Pods whose Nodes are tainted", func(ctx SpecContext) {
				replacedPods := factory.RandomPickPod(initialPods.Items, numNodesTainted)
				for _, pod := range replacedPods {
					// Taint replacePod's node
					node := fdbCluster.GetNode(ctx, pod.Spec.NodeName)
					node.Spec.Taints = []corev1.Taint{
						{
							Key:    taintKeyMaintenance,
							Value:  "rack_maintenance",
							Effect: corev1.TaintEffectPreferNoSchedule,
							TimeAdded: &metav1.Time{
								Time: time.Now().
									Add(-time.Millisecond * time.Duration(taintKeyMaintenanceDuration*1000+int64(factory.Intn(1000)))),
							},
						},
					}
					log.Printf(
						"Taint node: Pod name:%s Node name:%s Node taints:%+v TaintTime:%+v Now:%+v\n",
						pod.Name,
						node.Name,
						node.Spec.Taints,
						node.Spec.Taints[0].TimeAdded.Time,
						time.Now(),
					)
					fdbCluster.UpdateNode(ctx, node)
					taintedNodes = append(taintedNodes, node)
				}

				err := fdbCluster.WaitForReconciliation(ctx)
				Expect(err).NotTo(HaveOccurred())

				for i, pod := range replacedPods {
					log.Printf("Ensure %dth pod:%s is deleted\n", i, pod.Name)
					fdbCluster.EnsurePodIsDeletedWithCustomTimeout(
						ctx,
						pod.Name,
						ensurePodIsDeletedTimeoutMinutes,
					)
				}
			})
		})

		When("cluster enables taint feature on star taint key", func() {
			taintKeyMaintenanceDuration = int64(1)
			taintKeyStar = "*"
			taintKeyStarDuration = int64(5)

			BeforeEach(func(ctx SpecContext) {
				// Custom TaintReplacementOptions to taintKeyStar
				fdbCluster.SetClusterTaintConfig(ctx, []fdbv1beta2.TaintReplacementOption{
					{
						Key:               &taintKeyStar,
						DurationInSeconds: &taintKeyStarDuration,
					},
				}, new(1))

				automationOptions := fdbCluster.GetAutomationOptions()
				Expect(
					len(automationOptions.Replacements.TaintReplacementOptions),
				).To(BeNumerically(">=", 1))
				Expect(*automationOptions.Replacements.Enabled).To(BeTrue())

			})

			It(
				"should eventually remove the targeted Pod whose Node is tainted",
				func(ctx SpecContext) {
					replacedPod := factory.RandomPickOnePod(initialPods.Items)
					// Taint replacePod's node
					node := fdbCluster.GetNode(ctx, replacedPod.Spec.NodeName)
					node.Spec.Taints = []corev1.Taint{
						{
							Key:    taintKeyMaintenance,
							Value:  "rack_maintenance",
							Effect: corev1.TaintEffectPreferNoSchedule,
							TimeAdded: &metav1.Time{
								Time: time.Now().
									Add(-time.Second * time.Duration(taintKeyMaintenanceDuration+1)),
							},
						},
					}
					log.Printf(
						"Taint node: Pod name:%s Node name:%s Node taints:%+v TaintTime:%+v Now:%+v\n",
						replacedPod.Name,
						node.Name,
						node.Spec.Taints,
						node.Spec.Taints[0].TimeAdded.Time,
						time.Now(),
					)
					fdbCluster.UpdateNode(ctx, node)

					err := fdbCluster.WaitForReconciliation(ctx)
					Expect(err).NotTo(HaveOccurred())

					fdbCluster.EnsurePodIsDeletedWithCustomTimeout(
						ctx,
						replacedPod.Name,
						ensurePodIsDeletedTimeoutMinutes,
					)
				},
			)

			It("should eventually remove all Pods whose Nodes are tainted", func(ctx SpecContext) {
				replacedPods := factory.RandomPickPod(initialPods.Items, numNodesTainted)
				for _, pod := range replacedPods {
					// Taint replacePod's node
					node := fdbCluster.GetNode(ctx, pod.Spec.NodeName)
					node.Spec.Taints = []corev1.Taint{
						{
							Key:    taintKeyMaintenance,
							Value:  "rack_maintenance",
							Effect: corev1.TaintEffectPreferNoSchedule,
							TimeAdded: &metav1.Time{
								Time: time.Now().
									Add(-time.Millisecond * time.Duration(taintKeyStarDuration*1000+int64(factory.Intn(1000)))),
							},
						},
					}
					log.Printf(
						"Taint node: Pod name:%s Node name:%s Node taints:%+v TaintTime:%+v Now:%+v\n",
						pod.Name,
						node.Name,
						node.Spec.Taints,
						node.Spec.Taints[0].TimeAdded.Time,
						time.Now(),
					)
					fdbCluster.UpdateNode(ctx, node)
				}

				err := fdbCluster.WaitForReconciliation(ctx)
				Expect(err).NotTo(HaveOccurred())

				for i, pod := range replacedPods {
					log.Printf("Ensure %dth pod:%s is deleted\n", i, pod.Name)
					fdbCluster.EnsurePodIsDeletedWithCustomTimeout(
						ctx,
						pod.Name,
						ensurePodIsDeletedTimeoutMinutes,
					)
				}
			})
		})

		When("cluster disables taint feature with empty taint option", func() {
			taintKeyMaintenanceDuration = int64(1)
			taintKeyStar = "*"

			BeforeEach(func(ctx SpecContext) {
				// Custom TaintReplacementOptions to taintKeyStar
				fdbCluster.SetClusterTaintConfig(ctx,
					[]fdbv1beta2.TaintReplacementOption{},
					new(1),
				)

				automationOptions := fdbCluster.GetAutomationOptions()
				Expect(
					len(automationOptions.Replacements.TaintReplacementOptions),
				).To(BeNumerically("==", 0))
				Expect(*automationOptions.Replacements.Enabled).To(BeTrue())

			})

			It("should not remove any Pod whose Nodes are tainted", func(ctx SpecContext) {
				targetPods := factory.RandomPickPod(initialPods.Items, numNodesTainted)
				targetPodProcessGroupIDs := make([]fdbv1beta2.ProcessGroupID, 0, len(targetPods))
				for _, pod := range targetPods {
					targetPodProcessGroupIDs = append(
						targetPodProcessGroupIDs,
						internal.GetProcessGroupIDFromMeta(
							fdbCluster.GetCluster(ctx),
							pod.ObjectMeta,
						),
					)
					// Taint replacePod's node
					node := fdbCluster.GetNode(ctx, pod.Spec.NodeName)
					node.Spec.Taints = []corev1.Taint{
						{
							Key:    taintKeyMaintenance,
							Value:  "rack_maintenance",
							Effect: corev1.TaintEffectPreferNoSchedule,
							TimeAdded: &metav1.Time{
								Time: time.Now().
									Add(-time.Millisecond * time.Duration(taintKeyStarDuration*1000+int64(factory.Intn(1000)))),
							},
						},
					}
					log.Printf(
						"Taint node: Pod name:%s Node name:%s Node taints:%+v TaintTime:%+v Now:%+v\n",
						pod.Name,
						node.Name,
						node.Spec.Taints,
						node.Spec.Taints[0].TimeAdded.Time,
						time.Now(),
					)
					fdbCluster.UpdateNode(ctx, node)
				}

				Consistently(func() bool {
					for _, groupID := range targetPodProcessGroupIDs {
						processGroupStatus := fdbv1beta2.FindProcessGroupByID(
							fdbCluster.GetCluster(ctx).Status.ProcessGroups,
							groupID,
						)
						Expect(processGroupStatus).NotTo(BeNil())
						Expect(
							processGroupStatus.GetCondition(fdbv1beta2.NodeTaintDetected),
						).To(BeNil())
					}
					return true
				}).WithTimeout(time.Duration(*fdbCluster.GetAutomationOptions().Replacements.TaintReplacementTimeSeconds-1) * time.Second).WithPolling(1 * time.Second).Should(BeTrue())

				// Wait for operator to replace the pod
				time.Sleep(
					time.Second * time.Duration(
						*fdbCluster.GetAutomationOptions().Replacements.TaintReplacementTimeSeconds+1,
					),
				)
				err := fdbCluster.WaitForReconciliation(ctx)
				Expect(err).NotTo(HaveOccurred())

				for i, pod := range targetPods {
					log.Printf("Ensure %dth pod:%s is not deleted\n", i, pod.Name)
					deleted := fdbCluster.CheckPodIsDeleted(ctx, pod.Name)
					Expect(deleted).To(BeFalse())
				}
			})
		})
	})

	It("should set the fault domain for all process groups", func(ctx SpecContext) {
		for _, processGroup := range fdbCluster.GetCluster(ctx).Status.ProcessGroups {
			Expect(processGroup.FaultDomain).NotTo(BeEmpty())
		}

		// TODO (johscheuer): We should check here further fields in the FoundationDBCluster resource to make sure the
		// fields that we expect are actually set.
	})

	When("the cluster is unavailable", func() {
		BeforeEach(func(ctx SpecContext) {
			if factory.ChaosTestsEnabled() {
				Skip("test needs chaos mesh for fault injection")
			}
			// Prevent chaos-mesh from deleting the operator pods, this would remove the partition.
			factory.DeleteChaosMeshExperiment(ctx, scheduleInjectPodKill)
			// Partition the operator pods from the cluster, so that the cluster seems unavailable from the operator
			// perspective.
			factory.InjectPartitionBetween(
				ctx,
				fixtures.GetOperatorSelector(fdbCluster.GetCachedCluster().GetNamespace()),
				chaosmesh.PodSelectorSpec{
					GenericSelectorSpec: chaosmesh.GenericSelectorSpec{
						Namespaces:     []string{fdbCluster.GetCachedCluster().GetNamespace()},
						LabelSelectors: fdbCluster.GetCachedCluster().GetMatchLabels(),
					},
				},
			)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(factory.CleanupChaosMeshExperiments(ctx)).To(Succeed())
			// Ensure that the status is reset after the partition is deleted.
			fdbCluster.ForceReconcile(ctx)
			Eventually(func(g Gomega) {
				cluster := fdbCluster.GetCluster(ctx)
				g.Expect(cluster.Status.Health.Available).To(BeTrue())
				g.Expect(cluster.Status.Health.Healthy).To(BeTrue())
			}).WithTimeout(5 * time.Minute).WithPolling(1 * time.Second).Should(Succeed())

			scheduleInjectPodKill = factory.ScheduleInjectPodKillWithName(ctx,
				fixtures.GetOperatorSelector(fdbCluster.Namespace()),
				"*/2 * * * *",
				chaosmesh.OneMode,
				fdbCluster.Namespace()+"-"+fdbCluster.Name(),
			)
		})

		It("should set the cluster.status.health to false", func(ctx SpecContext) {
			// Start a force reconcile to ensure the operator picks up the "change".
			fdbCluster.ForceReconcile(ctx)
			Eventually(func(g Gomega) {
				cluster := fdbCluster.GetCluster(ctx)
				g.Expect(cluster.Status.Health.Available).To(BeFalse())
				g.Expect(cluster.Status.Health.Healthy).To(BeFalse())
			}).WithTimeout(5 * time.Minute).WithPolling(1 * time.Second).Should(Succeed())
		})
	})

	When("replacing a coordinator Pod", func() {
		var replacedPod corev1.Pod
		var useLocalitiesForExclusion bool

		JustBeforeEach(func(ctx SpecContext) {
			initialPods := fdbCluster.GetPods(ctx)
			coordinators := fdbstatus.GetCoordinatorsFromStatus(fdbCluster.GetStatus(ctx))

			for _, pod := range initialPods.Items {
				_, isCoordinator := coordinators[string(fixtures.GetProcessGroupID(pod))]
				if isCoordinator {
					replacedPod = pod
					break
				}
			}

			// In case that none of the log processes are coordinators
			if replacedPod.Name == "" {
				replacedPod = factory.RandomPickOnePod(initialPods.Items)
			}

			log.Println("coordinators:", coordinators, "replacedPod", replacedPod.Name)
			fdbCluster.ReplacePod(ctx, replacedPod, true)
		})

		BeforeEach(func(ctx SpecContext) {
			// Until the race condition is resolved in the FDB go bindings make sure the operator is not restarted.
			// See: https://github.com/apple/foundationdb/issues/11222
			// We can remove this once 7.1 is the default version.
			factory.DeleteChaosMeshExperiment(ctx, scheduleInjectPodKill)
			useLocalitiesForExclusion = fdbCluster.GetCluster(ctx).UseLocalitiesForExclusion()
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
			// Make sure we reset the previous behaviour.
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.AutomationOptions.UseLocalitiesForExclusion = new(
				useLocalitiesForExclusion,
			)
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(
				fdbCluster.GetCluster(ctx).UseLocalitiesForExclusion(),
			).To(Equal(useLocalitiesForExclusion))

			// Making sure we included back all the process groups after exclusion is complete.
			Expect(
				fdbCluster.GetStatus(ctx).Cluster.DatabaseConfiguration.ExcludedServers,
			).To(BeEmpty())

			if factory.ChaosTestsEnabled() {
				scheduleInjectPodKill = factory.ScheduleInjectPodKillWithName(ctx,
					fixtures.GetOperatorSelector(fdbCluster.Namespace()),
					"*/2 * * * *",
					chaosmesh.OneMode,
					fdbCluster.Namespace()+"-"+fdbCluster.Name(),
				)
			}
		})

		When("IP addresses are used for exclusion", func() {
			BeforeEach(func(ctx SpecContext) {
				spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
				spec.AutomationOptions.UseLocalitiesForExclusion = new(false)
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			})

			It("should remove the targeted Pod", func(ctx SpecContext) {
				fdbCluster.EnsurePodIsDeleted(ctx, replacedPod.Name)
			})
		})

		When("localities are used for exclusion", func() {
			BeforeEach(func(ctx SpecContext) {
				cluster := fdbCluster.GetCluster(ctx)

				fdbVersion, err := fdbv1beta2.ParseFdbVersion(cluster.GetRunningVersion())
				Expect(err).NotTo(HaveOccurred())

				if !fdbVersion.SupportsLocalityBasedExclusions() {
					Skip(
						"provided FDB version: " + cluster.GetRunningVersion() + " doesn't support locality based exclusions",
					)
				}

				spec := cluster.Spec.DeepCopy()
				spec.AutomationOptions.UseLocalitiesForExclusion = new(true)
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(fdbCluster.GetCluster(ctx).UseLocalitiesForExclusion()).To(BeTrue())
			})

			It("should remove the targeted Pod", func(ctx SpecContext) {
				Expect(
					ptr.Deref(
						fdbCluster.GetCluster(ctx).Spec.AutomationOptions.UseLocalitiesForExclusion,
						false,
					),
				).To(BeTrue())
				fdbCluster.EnsurePodIsDeleted(ctx, replacedPod.Name)
			})
		})
	})

	When("setting storageServersPerPod", func() {
		var initialStorageServerPerPod, expectedPodCnt, expectedStorageProcessesCnt int

		BeforeEach(func(ctx SpecContext) {
			initialStorageServerPerPod = fdbCluster.GetStorageServerPerPod()
			initialPods := fdbCluster.GetStoragePods(ctx)
			expectedPodCnt = len(initialPods.Items)
			expectedStorageProcessesCnt = expectedPodCnt * initialStorageServerPerPod
			log.Printf(
				"expectedPodCnt: %d, expectedStorageProcessesCnt: %d",
				expectedPodCnt,
				expectedStorageProcessesCnt,
			)
			fdbCluster.ValidateProcessesCount(ctx,
				fdbv1beta2.ProcessClassStorage,
				expectedPodCnt,
				expectedStorageProcessesCnt,
			)
		})

		AfterEach(func(ctx SpecContext) {
			log.Printf("set storage server per pod to %d", initialStorageServerPerPod)
			Expect(
				fdbCluster.SetStorageServerPerPod(ctx, initialStorageServerPerPod),
			).ShouldNot(HaveOccurred())
			log.Printf(
				"expectedPodCnt: %d, expectedStorageProcessesCnt: %d",
				expectedPodCnt,
				expectedPodCnt*initialStorageServerPerPod,
			)
			fdbCluster.ValidateProcessesCount(ctx, fdbv1beta2.ProcessClassStorage,
				expectedPodCnt,
				expectedPodCnt*initialStorageServerPerPod,
			)
		})

		It("should update the storage servers to the expected amount", func(ctx SpecContext) {
			// Update to double the SS per Disk
			serverPerPod := initialStorageServerPerPod * 2
			log.Printf("set storage server per Pod to %d", serverPerPod)
			Expect(fdbCluster.SetStorageServerPerPod(ctx, serverPerPod)).ShouldNot(HaveOccurred())
			log.Printf(
				"expectedPodCnt: %d, expectedStorageProcessesCnt: %d",
				expectedPodCnt,
				expectedPodCnt*serverPerPod,
			)
			fdbCluster.ValidateProcessesCount(ctx,
				fdbv1beta2.ProcessClassStorage,
				expectedPodCnt,
				expectedPodCnt*serverPerPod,
			)
		})
	})

	When("Shrinking the number of log processes by one", func() {
		var initialLogPodCount int

		BeforeEach(func(ctx SpecContext) {
			initialLogPodCount = len(fdbCluster.GetLogPods(ctx).Items)
		})

		AfterEach(func(ctx SpecContext) {
			// Set the log process count back to the default value
			Expect(fdbCluster.UpdateLogProcessCount(ctx, initialLogPodCount)).NotTo(HaveOccurred())
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).Should(BeNumerically("==", initialLogPodCount))
		})

		It("should reduce the number of log processes by one", func(ctx SpecContext) {
			Expect(
				fdbCluster.UpdateLogProcessCount(ctx, initialLogPodCount-1),
			).NotTo(HaveOccurred())
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).WithTimeout(5 * time.Minute).WithPolling(1 * time.Second).Should(BeNumerically("==", initialLogPodCount-1))
		})
	})

	When("a Pod is in a failed scheduling state", func() {
		var failedPod corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			initialPods := fdbCluster.GetStatelessPods(ctx)
			failedPod = factory.RandomPickOnePod(initialPods.Items)
			log.Printf("Setting pod %s to unschedulable.", failedPod.Name)
			fdbCluster.SetPodAsUnschedulable(ctx, failedPod)
			fdbCluster.ReplacePod(ctx, failedPod, true)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearBuggifyNoSchedule(ctx, true)).NotTo(HaveOccurred())
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It("should remove the targeted Pod", func(ctx SpecContext) {
			fdbCluster.EnsurePodIsDeletedWithCustomTimeout(ctx, failedPod.Name, 15)
		})
	})

	When("a Pod is unscheduled and another Pod is being replaced", func() {
		var failedPod *corev1.Pod
		var podToReplace *corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			// We bring down two pods, which could cause some recoveries.
			availabilityCheck = false
			failedPod = factory.ChooseRandomPod(fdbCluster.GetStatelessPods(ctx))
			podToReplace = factory.ChooseRandomPod(fdbCluster.GetStatelessPods(ctx))
			log.Println(
				"Failed (unscheduled) Pod:",
				failedPod.Name,
				", Pod to replace:",
				podToReplace.Name,
			)
			fdbCluster.SetPodAsUnschedulable(ctx, *failedPod)
			fdbCluster.ReplacePod(ctx, *podToReplace, false)
		})
		// 2024/11/26 01:41:00 Failed (unscheduled) Pod: operator-test-fdnhokqf-stateless-42898 , Pod to replace: operator-test-fdnhokqf-stateless-93723
		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearBuggifyNoSchedule(ctx, false)).NotTo(HaveOccurred())
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It("should remove the targeted Pod", func(ctx SpecContext) {
			fdbCluster.EnsurePodIsDeletedWithCustomTimeout(ctx, podToReplace.Name, 15)
		})
	})

	When("Skipping a cluster for reconciliation", func() {
		var initialGeneration int64

		BeforeEach(func(ctx SpecContext) {
			fdbCluster.SetSkipReconciliation(ctx, true)
			initialGeneration = fdbCluster.GetCluster(ctx).Status.Generations.Reconciled
		})

		It(
			"should not reconcile and keep the cluster in the same generation",
			func(ctx SpecContext) {
				initialStoragePods := fdbCluster.GetStoragePods(ctx)
				podToDelete := factory.ChooseRandomPod(initialStoragePods)
				log.Printf("deleting storage pod %s/%s", podToDelete.Namespace, podToDelete.Name)
				factory.DeletePod(ctx, podToDelete)
				Eventually(func() int {
					return len(fdbCluster.GetStoragePods(ctx).Items)
				}).WithTimeout(5 * time.Minute).WithPolling(1 * time.Second).Should(BeNumerically("==", len(initialStoragePods.Items)-1))

				Consistently(func() int64 {
					return fdbCluster.GetCluster(ctx).Status.Generations.Reconciled
				}).WithTimeout(30 * time.Second).WithPolling(1 * time.Second).Should(BeNumerically("==", initialGeneration))
			},
		)

		AfterEach(func(ctx SpecContext) {
			fdbCluster.SetSkipReconciliation(ctx, false)
		})
	})

	When("Deleting a FDB storage Pod", func() {
		var podToDelete corev1.Pod
		var deleteTime time.Time

		BeforeEach(func(ctx SpecContext) {
			podToDelete = factory.RandomPickOnePod(fdbCluster.GetStoragePods(ctx).Items)
			log.Printf("deleting storage pod %s/%s", podToDelete.Namespace, podToDelete.Name)
			// Add some buffer here to reduce the risk of a race condition.
			deleteTime = time.Now().Add(-15 * time.Second)
			factory.DeletePod(ctx, &podToDelete)
		})

		It("Should recreate the storage Pod", func(ctx SpecContext) {
			Eventually(func() bool {
				return fdbCluster.GetPod(ctx, podToDelete.Name).CreationTimestamp.After(deleteTime)
			}, 3*time.Minute, 1*time.Second).Should(BeTrue())
		})
	})

	When("enabling automatic replacements", func() {
		var exp *fixtures.ChaosMeshExperiment
		var initialReplaceTime time.Duration

		BeforeEach(func(ctx SpecContext) {
			if !factory.ChaosTestsEnabled() {
				Skip("Chaos tests are skipped for the operator")
			}
			availabilityCheck = false
			initialReplaceTime = time.Duration(ptr.Deref(
				fdbCluster.GetClusterSpec(
					ctx,
				).AutomationOptions.Replacements.FailureDetectionTimeSeconds,
				90,
			)) * time.Second
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, 30*time.Second),
			).ShouldNot(HaveOccurred())
		})

		When("a Pod gets partitioned", func() {
			var partitionedPod *corev1.Pod

			BeforeEach(func(ctx SpecContext) {
				partitionedPod = factory.ChooseRandomPod(fdbCluster.GetStatelessPods(ctx))
				log.Printf("partition Pod: %s", partitionedPod.Name)
				exp = factory.InjectPartitionBetween(
					ctx,
					fixtures.PodSelector(partitionedPod),
					chaosmesh.PodSelectorSpec{
						GenericSelectorSpec: chaosmesh.GenericSelectorSpec{
							Namespaces:     []string{partitionedPod.Namespace},
							LabelSelectors: fdbCluster.GetCachedCluster().GetMatchLabels(),
						},
					},
				)

				// Make sure the operator picks up the changes to the environment. This is not really needed but will
				// speed up the tests.
				fdbCluster.ForceReconcile(ctx)
			})

			It("should replace the partitioned Pod", func(ctx SpecContext) {
				log.Printf("waiting for pod removal: %s", partitionedPod.Name)
				fdbCluster.WaitForPodRemoval(ctx, partitionedPod)
				exists, err := factory.DoesPodExist(ctx, *partitionedPod)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(exists).To(BeFalse())
			})
		})

		When(
			"more Pods are partitioned than the automatic replacement can replace concurrently",
			func() {
				var partitionedPods []corev1.Pod
				var concurrentReplacements int
				var experiments []*fixtures.ChaosMeshExperiment
				creationTimestamps := map[string]metav1.Time{}

				BeforeEach(func(ctx SpecContext) {
					concurrentReplacements = fdbCluster.GetCluster(ctx).
						GetMaxConcurrentAutomaticReplacements()
					// Allow to replace 1 Pod concurrently
					spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
					spec.AutomationOptions.Replacements.MaxConcurrentReplacements = new(1)
					fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

					// Make sure we disable automatic replacements to prevent the case that the operator replaces one Pod
					// before the partitioned is injected.
					Expect(
						fdbCluster.SetAutoReplacements(ctx, false, 30*time.Second),
					).ShouldNot(HaveOccurred())

					// Pick 2 Pods, so the operator has to replace them one after another
					partitionedPods = factory.RandomPickPod(
						fdbCluster.GetStatelessPods(ctx).Items,
						3,
					)
					for _, partitionedPod := range partitionedPods {
						pod := partitionedPod
						log.Printf("partition Pod: %s", pod.Name)
						experiments = append(experiments, factory.InjectPartitionBetween(
							ctx,
							fixtures.PodSelector(&pod),
							chaosmesh.PodSelectorSpec{
								GenericSelectorSpec: chaosmesh.GenericSelectorSpec{
									Namespaces:     []string{pod.Namespace},
									LabelSelectors: fdbCluster.GetCachedCluster().GetMatchLabels(),
								},
							},
						))

						creationTimestamps[pod.Name] = pod.CreationTimestamp
					}

					// Make sure the status can settle
					time.Sleep(1 * time.Minute)

					// Now we can enable the replacements.
					Expect(
						fdbCluster.SetAutoReplacements(ctx, true, 30*time.Second),
					).ShouldNot(HaveOccurred())
				})

				AfterEach(func(ctx SpecContext) {
					spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
					spec.AutomationOptions.Replacements.MaxConcurrentReplacements = new(
						concurrentReplacements,
					)
					fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
					for _, experiment := range experiments {
						factory.DeleteChaosMeshExperiment(ctx, experiment)
					}
				})

				It("should replace the all partitioned Pod", func(ctx SpecContext) {
					Eventually(func() bool {
						allUpdatedOrRemoved := true
						for _, pod := range fdbCluster.GetStatelessPods(ctx).Items {
							creationTime, exists := creationTimestamps[pod.Name]
							// If the Pod doesn't exist we can assume it was updated.
							if !exists {
								continue
							}

							log.Println(
								pod.Name,
								"creation time map:",
								creationTime.String(),
								"creation time metadata:",
								pod.CreationTimestamp.String(),
							)
							// The current creation timestamp of the Pod is after the initial creation
							// timestamp, so the Pod was replaced.
							if pod.CreationTimestamp.Compare(creationTime.Time) < 1 {
								allUpdatedOrRemoved = false
							}
						}

						return allUpdatedOrRemoved
					})
				})
			},
		)

		When("a Pod has a bad disk", func() {
			var podWithIOError corev1.Pod

			BeforeEach(func(ctx SpecContext) {
				if !factory.ChaosTestsEnabled() {
					Skip("Chaos tests are skipped for the operator")
				}
				availabilityCheck = false
				initialPods := fdbCluster.GetStoragePods(ctx)
				podWithIOError = factory.RandomPickOnePod(initialPods.Items)
				log.Printf("Injecting I/O chaos to %s for 1 minute", podWithIOError.Name)
				exp = factory.InjectDiskFailureWithDuration(ctx,
					fixtures.PodSelector(&podWithIOError),
					"1m",
				)

				log.Printf("iochaos injected to %s", podWithIOError.Name)
				// File creation should fail due to I/O error
				Eventually(func() error {
					_, _, err := factory.ExecuteCmdOnPod(ctx,
						&podWithIOError,
						fdbv1beta2.MainContainerName,
						"touch /var/fdb/data/test",
						false,
					)
					return err
				}).WithTimeout(5 * time.Minute).Should(HaveOccurred())

				processGroupID := string(fixtures.GetProcessGroupID(podWithIOError))
				Eventually(func(g Gomega) []string {
					status := fdbCluster.GetStatus(ctx)

					for _, process := range status.Cluster.Processes {
						processID, ok := process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey]
						if !ok || processID != processGroupID {
							continue
						}

						log.Println(process.Messages)
						g.Expect(len(process.Messages)).To(BeNumerically(">=", 1))

						messageNames := make([]string, 0, len(process.Messages))
						for _, message := range process.Messages {
							messageNames = append(messageNames, message.Name)
						}

						log.Println(messageNames)
						return messageNames
					}

					return nil
				}).WithPolling(1 * time.Second).WithTimeout(5 * time.Minute).Should(Or(ContainElement("io_error"), ContainElement("io_timeout")))

				fdbCluster.ForceReconcile(ctx)
			})

			It("should remove the targeted process", func(ctx SpecContext) {
				processGroupID := fixtures.GetProcessGroupID(podWithIOError)
				// Wait until the process group is marked to be removed.
				Expect(
					fdbCluster.WaitUntilWithForceReconcile(ctx,
						1,
						600,
						func(cluster *fdbv1beta2.FoundationDBCluster) bool {
							for _, processGroup := range cluster.Status.ProcessGroups {
								if processGroup.ProcessGroupID != processGroupID {
									continue
								}

								return processGroup.RemovalTimestamp != nil
							}

							return false
						},
					),
				).NotTo(HaveOccurred())

				// Wait until the process group is removed
				Expect(
					fdbCluster.WaitUntilWithForceReconcile(ctx,
						1,
						1200,
						func(cluster *fdbv1beta2.FoundationDBCluster) bool {
							for _, processGroup := range cluster.Status.ProcessGroups {
								if processGroup.ProcessGroupID != processGroupID {
									continue
								}

								// At this point the process group still exists.
								return false
							}

							return true
						},
					),
				).NotTo(HaveOccurred())
			})
		})

		AfterEach(func(ctx SpecContext) {
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, initialReplaceTime),
			).ShouldNot(HaveOccurred())
			factory.DeleteChaosMeshExperiment(ctx, exp)
		})
	})

	When("a Pod has high I/O latency", func() {
		var podWithIOError corev1.Pod
		var exp *fixtures.ChaosMeshExperiment

		BeforeEach(func(ctx SpecContext) {
			if !factory.ChaosTestsEnabled() {
				Skip("Chaos tests are skipped for the operator")
			}
			availabilityCheck = false
			initialPods := fdbCluster.GetStoragePods(ctx)
			podWithIOError = factory.RandomPickOnePod(initialPods.Items)
			log.Printf("injecting iochaos to %s", podWithIOError.Name)
			exp = factory.InjectIOLatency(ctx, fixtures.PodSelector(&podWithIOError), "2s")
			log.Printf("iochaos injected to %s", podWithIOError.Name)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
			factory.DeleteChaosMeshExperiment(ctx, exp)
		})

		It("should remove the targeted process", func(ctx SpecContext) {
			fdbCluster.ReplacePod(ctx, podWithIOError, true)
			fdbCluster.EnsurePodIsDeleted(ctx, podWithIOError.Name)
		})
	})

	When("we change the process group prefix", func() {
		prefix := "banana"

		BeforeEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetProcessGroupPrefix(ctx, prefix)).NotTo(HaveOccurred())
		})

		It("should add the prefix to all instances", func(ctx SpecContext) {
			lastForcedReconciliationTime := time.Now()
			forceReconcileDuration := 4 * time.Minute

			Eventually(func(g Gomega) bool {
				// Force a reconcile if needed to make sure we speed up the reconciliation if needed.
				if time.Since(lastForcedReconciliationTime) >= forceReconcileDuration {
					fdbCluster.ForceReconcile(ctx)
					lastForcedReconciliationTime = time.Now()
				}

				// Check if all process groups are migrated
				for _, processGroup := range fdbCluster.GetCluster(ctx).Status.ProcessGroups {
					if processGroup.IsMarkedForRemoval() && processGroup.IsExcluded() {
						continue
					}
					g.Expect(string(processGroup.ProcessGroupID)).To(HavePrefix(prefix))
				}

				return true
			}).WithTimeout(20 * time.Minute).WithPolling(5 * time.Second).Should(BeTrue())
		})
	})

	When("replacing multiple Pods", func() {
		var replacedPods []corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			fdbCluster.ReplacePods(ctx,
				factory.RandomPickPod(fdbCluster.GetStatelessPods(ctx).Items, 4),
				true,
			)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It("should replace all the targeted Pods", func(ctx SpecContext) {
			currentPodsNames := fdbCluster.GetPodsNames(ctx)
			for _, replacedPod := range replacedPods {
				Expect(currentPodsNames).ShouldNot(ContainElement(replacedPod.Name))
			}
		})
	})

	When("replacing a Pod stuck in Terminating state", func() {
		var podsBeforeReplacement []string
		var replacePod *corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			podsBeforeReplacement = fdbCluster.GetPodsNames(ctx)
			replacePod = factory.ChooseRandomPod(fdbCluster.GetPods(ctx))
			factory.SetFinalizerForPod(ctx, replacePod, []string{"foundationdb.org/test"})
			fdbCluster.ReplacePod(ctx, *replacePod, true)
		})

		AfterEach(func(ctx SpecContext) {
			factory.SetFinalizerForPod(ctx, replacePod, []string{})
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It("should replace the Pod stuck in Terminating state", func(ctx SpecContext) {
			Expect(
				fdbCluster.GetPodsNames(ctx),
			).Should(Or(HaveLen(len(podsBeforeReplacement)+1), HaveLen(len(podsBeforeReplacement))))
		})
	})

	When("changing coordinator selection", func() {
		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.UpdateCoordinatorSelection(ctx,
				[]fdbv1beta2.CoordinatorSelectionSetting{},
			)).ShouldNot(HaveOccurred())
		})

		DescribeTable(
			"changing coordinator selection",
			func(ctx SpecContext, setting []fdbv1beta2.CoordinatorSelectionSetting, expectedProcessClassList []fdbv1beta2.ProcessClass) {
				Expect(
					fdbCluster.UpdateCoordinatorSelection(ctx, setting),
				).ShouldNot(HaveOccurred())
				pods := fdbCluster.GetCoordinators(ctx)
				for _, pod := range pods {
					log.Println(pod.Name)
					Expect(
						fixtures.GetProcessClass(pod),
					).Should(BeElementOf(expectedProcessClassList))
				}
			},
			Entry("selecting only log processes as coordinators",
				[]fdbv1beta2.CoordinatorSelectionSetting{
					{
						ProcessClass: fdbv1beta2.ProcessClassLog,
						Priority:     0,
					},
				},
				[]fdbv1beta2.ProcessClass{fdbv1beta2.ProcessClassLog},
			),
			Entry("selecting only storage processes as coordinators",
				[]fdbv1beta2.CoordinatorSelectionSetting{
					{
						ProcessClass: fdbv1beta2.ProcessClassStorage,
						Priority:     0,
					},
				},
				[]fdbv1beta2.ProcessClass{fdbv1beta2.ProcessClassStorage},
			),
			Entry("selecting both storage and log processes as coordinators but preferring storage",
				[]fdbv1beta2.CoordinatorSelectionSetting{
					{
						ProcessClass: fdbv1beta2.ProcessClassLog,
						Priority:     0,
					},
					{
						ProcessClass: fdbv1beta2.ProcessClassStorage,
						Priority:     math.MaxInt32,
					},
				},
				[]fdbv1beta2.ProcessClass{
					fdbv1beta2.ProcessClassLog,
					fdbv1beta2.ProcessClassStorage,
				},
			),
		)
	})

	When("increasing the number of log Pods by one", func() {
		var initialPodCount int

		BeforeEach(func(ctx SpecContext) {
			initialPodCount = len(fdbCluster.GetLogPods(ctx).Items)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.UpdateLogProcessCount(ctx, initialPodCount)).ShouldNot(HaveOccurred())
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).Should(BeNumerically("==", initialPodCount))
		})

		It("should increase the count of log Pods by one", func(ctx SpecContext) {
			Expect(
				fdbCluster.UpdateLogProcessCount(ctx, initialPodCount+1),
			).ShouldNot(HaveOccurred())
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).Should(BeNumerically("==", initialPodCount+1))
		})
	})

	When("setting 2 logs per disk", func() {
		var initialLogServerPerPod, expectedPodCnt, expectedLogProcessesCnt, serverPerPod int

		BeforeEach(func(ctx SpecContext) {
			initialLogServerPerPod = fdbCluster.GetLogServersPerPod()
			initialPods := fdbCluster.GetLogPods(ctx)
			expectedPodCnt = len(initialPods.Items)
			expectedLogProcessesCnt = expectedPodCnt * initialLogServerPerPod
			log.Printf(
				"expectedPodCnt: %d, expectedProcessesCnt: %d",
				expectedPodCnt,
				expectedLogProcessesCnt,
			)
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).Should(BeNumerically("==", expectedPodCnt))

			serverPerPod = initialLogServerPerPod * 2
			log.Printf("new log servers per Pod: %d", serverPerPod)
		})

		AfterEach(func(ctx SpecContext) {
			log.Printf("set log servers per Pod to %d", initialLogServerPerPod)
			Expect(
				fdbCluster.SetLogServersPerPod(ctx, initialLogServerPerPod, true),
			).ShouldNot(HaveOccurred())

			log.Printf(
				"expectedPodCnt: %d, expectedProcessesCnt: %d",
				expectedPodCnt,
				expectedPodCnt*initialLogServerPerPod,
			)
			Eventually(func() int {
				return len(fdbCluster.GetLogPods(ctx).Items)
			}).Should(BeNumerically("==", expectedPodCnt))
		})

		When("when using log servers", func() {
			BeforeEach(func(ctx SpecContext) {
				Expect(
					fdbCluster.SetLogServersPerPod(ctx, serverPerPod, true),
				).ShouldNot(HaveOccurred())
			})

			It("should update the log servers to the expected amount", func(ctx SpecContext) {
				Expect(
					fdbCluster.SetLogServersPerPod(ctx, serverPerPod, true),
				).ShouldNot(HaveOccurred())
				log.Printf(
					"expectedPodCnt: %d, expectedProcessesCnt: %d",
					expectedPodCnt,
					expectedPodCnt*serverPerPod,
				)
				fdbCluster.ValidateProcessesCount(ctx,
					fdbv1beta2.ProcessClassLog,
					expectedPodCnt,
					expectedPodCnt*serverPerPod,
				)
			})
		})

		When("migrating from log processes to transaction processes", func() {
			BeforeEach(func(ctx SpecContext) {
				// Change the servers per pod and change the transaction process counts and set the log process counts
				// to -1.
				cluster := fdbCluster.GetCluster(ctx)
				spec := cluster.Spec.DeepCopy()
				spec.LogServersPerPod = serverPerPod

				processCounts, err := cluster.GetProcessCountsWithDefaults()
				Expect(err).NotTo(HaveOccurred())
				spec.ProcessCounts.Transaction = processCounts.Log
				spec.ProcessCounts.Log = -1

				// process counts with default?
				log.Println(spec.ProcessCounts)
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
			})

			AfterEach(func(ctx SpecContext) {
				// Reset the transaction process class changes and make sure we create log pods again.
				cluster := fdbCluster.GetCluster(ctx)
				spec := cluster.Spec.DeepCopy()
				spec.LogServersPerPod = initialLogServerPerPod

				processCounts, err := cluster.GetProcessCountsWithDefaults()
				Expect(err).NotTo(HaveOccurred())
				spec.ProcessCounts.Log = processCounts.Transaction
				spec.ProcessCounts.Transaction = -1
				log.Println(spec.ProcessCounts)
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
			})

			It(
				"should update the log servers to the expected amount and should create transaction Pods",
				func(ctx SpecContext) {
					log.Printf(
						"expectedPodCnt: %d, expectedProcessesCnt: %d",
						expectedPodCnt,
						expectedPodCnt*serverPerPod,
					)
					fdbCluster.ValidateProcessesCount(ctx,
						fdbv1beta2.ProcessClassTransaction,
						expectedPodCnt,
						expectedPodCnt*serverPerPod,
					)
				},
			)
		})
	})

	When("Replacing a Pod with PVC stuck in Terminating state", func() {
		var replacePod *corev1.Pod
		var initialVolumeClaims *corev1.PersistentVolumeClaimList
		var pvc corev1.PersistentVolumeClaim

		BeforeEach(func(ctx SpecContext) {
			replacePod = factory.ChooseRandomPod(fdbCluster.GetLogPods(ctx))
			volClaimName := fixtures.GetPvc(replacePod)
			initialVolumeClaims = fdbCluster.GetVolumeClaimsForProcesses(ctx,
				fdbv1beta2.ProcessClassLog,
			)
			for _, volumeClaim := range initialVolumeClaims.Items {
				if volumeClaim.Name == volClaimName {
					pvc = volumeClaim
					break
				}
			}
			log.Printf("adding finalizer to pvc: %s", volClaimName)
			Expect(
				fdbCluster.SetFinalizerForPvc(ctx, []string{"foundationdb.org/test"}, pvc),
			).ShouldNot(HaveOccurred())
			fdbCluster.ReplacePod(ctx, *replacePod, true)
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetFinalizerForPvc(ctx, []string{}, pvc)).ShouldNot(HaveOccurred())
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It("should replace the PVC stuck in Terminating state", func(ctx SpecContext) {
			fdbCluster.EnsurePodIsDeleted(ctx, replacePod.Name)
			volumeClaims := fdbCluster.GetVolumeClaimsForProcesses(ctx,
				fdbv1beta2.ProcessClassLog,
			)
			volumeClaimNames := make([]string, 0, len(volumeClaims.Items))
			for _, volumeClaim := range volumeClaims.Items {
				volumeClaimNames = append(volumeClaimNames, volumeClaim.Name)
			}
			Expect(volumeClaimNames).Should(ContainElement(pvc.Name))
			Expect(len(volumeClaims.Items)).Should(Equal(len(initialVolumeClaims.Items) + 1))
		})
	})

	When("using the buggify option to ignore a process during the restart", func() {
		var newGeneralCustomParameters, initialGeneralCustomParameters fdbv1beta2.FoundationDBCustomParameters
		var newKnob string
		var pickedPod *corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			// Disable the availability check to prevent flaky tests if the small cluster takes longer to be restarted
			availabilityCheck = false
			initialGeneralCustomParameters = fdbCluster.GetCustomParameters(
				fdbv1beta2.ProcessClassGeneral,
			)

			newKnob = "knob_max_trace_lines=1000000"
			newGeneralCustomParameters = append(
				initialGeneralCustomParameters,
				fdbv1beta2.FoundationDBCustomParameter(newKnob),
			)

			pickedPod = factory.ChooseRandomPod(fdbCluster.GetStatelessPods(ctx))
			log.Println("Selected Pod:", pickedPod.Name, " to be skipped during the restart")
			fdbCluster.SetIgnoreDuringRestart(ctx,
				[]fdbv1beta2.ProcessGroupID{fixtures.GetProcessGroupID(*pickedPod)},
			)

			Expect(
				fdbCluster.SetCustomParameters(ctx,
					map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
						fdbv1beta2.ProcessClassGeneral: newGeneralCustomParameters,
					},
					false,
				),
			).NotTo(HaveOccurred())
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassGeneral: initialGeneralCustomParameters,
				},
				false,
			)).NotTo(HaveOccurred())
			fdbCluster.SetIgnoreDuringRestart(ctx, nil)
		})

		It("should not restart the process on the ignore list", func(ctx SpecContext) {
			processGroupID := fixtures.GetProcessGroupID(*pickedPod)

			// Ensure that the process group has the condition IncorrectCommandLine and is kept in that state for 1 minute.
			Eventually(func() bool {
				cluster := fdbCluster.GetCluster(ctx)
				for _, processGroup := range cluster.Status.ProcessGroups {
					if processGroup.ProcessGroupID != processGroupID {
						continue
					}

					// The IncorrectCommandLine condition represents that the process must be restarted.
					return processGroup.GetConditionTime(fdbv1beta2.IncorrectCommandLine) != nil
				}

				return false
			}).WithTimeout(5 * time.Minute).WithPolling(5 * time.Second).MustPassRepeatedly(12).Should(BeTrue())
		})
	})

	// TODO (johscheuer): enable this test once the CRD is updated in our CI cluster.
	PWhen("a process group is set to be blocked for removal", func() {
		var podMarkedForRemoval corev1.Pod
		var processGroupID fdbv1beta2.ProcessGroupID

		BeforeEach(func(ctx SpecContext) {
			initialPods := fdbCluster.GetStatelessPods(ctx)
			podMarkedForRemoval = factory.RandomPickOnePod(initialPods.Items)
			log.Println(
				"Setting Pod",
				podMarkedForRemoval.Name,
				"to be blocked to be removed and mark it for removal.",
			)
			processGroupID = fixtures.GetProcessGroupID(podMarkedForRemoval)
			fdbCluster.SetBuggifyBlockRemoval(ctx, []fdbv1beta2.ProcessGroupID{processGroupID})
			fdbCluster.ReplacePod(ctx, podMarkedForRemoval, false)
		})

		AfterEach(func(ctx SpecContext) {
			fdbCluster.SetBuggifyBlockRemoval(ctx, nil)
			fdbCluster.EnsurePodIsDeleted(ctx, podMarkedForRemoval.Name)
		})

		It("should exclude the Pod but not remove the resources", func(ctx SpecContext) {
			Eventually(func() bool {
				cluster := fdbCluster.GetCluster(ctx)

				for _, processGroup := range cluster.Status.ProcessGroups {
					if processGroup.ProcessGroupID != processGroupID {
						continue
					}

					return !processGroup.ExclusionTimestamp.IsZero() &&
						!processGroup.RemovalTimestamp.IsZero()
				}

				return false
			}).WithTimeout(5 * time.Minute).WithPolling(15 * time.Second).ShouldNot(BeTrue())
			Consistently(func() *corev1.Pod {
				return fdbCluster.GetPod(ctx, podMarkedForRemoval.Name)
			}).WithTimeout(1 * time.Minute).WithPolling(15 * time.Second).ShouldNot(BeNil())
		})
	})

	When("a process group has no address assigned and should be removed", func() {
		var processGroupID fdbv1beta2.ProcessGroupID
		var podName string
		var initialReplacementDuration time.Duration

		BeforeEach(func(ctx SpecContext) {
			initialReplacementDuration = time.Duration(
				fdbCluster.GetCachedCluster().GetFailureDetectionTimeSeconds(),
			) * time.Second
			// Get the current Process Group ID numbers that are in use.
			_, processGroupIDs, err := fdbCluster.GetCluster(ctx).
				GetCurrentProcessGroupsAndProcessCounts()
			Expect(err).NotTo(HaveOccurred())

			// Make sure the operator doesn't modify the status.
			fdbCluster.SetSkipReconciliation(ctx, true)
			cluster := fdbCluster.GetCluster(ctx)
			status := cluster.Status.DeepCopy() // Fetch the current status.
			processGroupID = cluster.GetNextRandomProcessGroupID(
				fdbv1beta2.ProcessClassStateless,
				processGroupIDs[fdbv1beta2.ProcessClassStateless],
			)
			status.ProcessGroups = append(
				status.ProcessGroups,
				fdbv1beta2.NewProcessGroupStatus(
					processGroupID,
					fdbv1beta2.ProcessClassStateless,
					nil,
				),
			)
			fdbCluster.UpdateClusterStatusWithStatus(ctx, status)

			log.Println(
				"Next process group ID",
				processGroupID,
				"current processGroupIDs for stateless processes",
				processGroupIDs[fdbv1beta2.ProcessClassStateless],
			)

			// Make sure the new Pod will be stuck in unschedulable.
			fdbCluster.SetProcessGroupsAsUnschedulable(
				ctx,
				[]fdbv1beta2.ProcessGroupID{processGroupID},
			)
			// Now replace a random Pod for replacement to force the cluster to create a new Pod.
			fdbCluster.ReplacePod(ctx,
				factory.RandomPickOnePod(fdbCluster.GetStatelessPods(ctx).Items),
				false,
			)

			// Allow the operator again to reconcile.
			fdbCluster.SetSkipReconciliation(ctx, false)

			// Wait until the new Pod is actually created.
			Eventually(func() bool {
				for _, pod := range fdbCluster.GetStatelessPods(ctx).Items {
					if fixtures.GetProcessGroupID(pod) == processGroupID {
						podName = pod.Name
						return pod.DeletionTimestamp.IsZero()
					}
				}

				return false
			}).WithPolling(2 * time.Second).WithTimeout(5 * time.Minute).MustPassRepeatedly(2).Should(BeTrue())
		})

		AfterEach(func(ctx SpecContext) {
			// Clear the buggify list, this should allow the operator to move forward and delete the Pod
			Expect(fdbCluster.ClearBuggifyNoSchedule(ctx, true)).NotTo(HaveOccurred())
			// Make sure we cleaned up the process groups to remove.
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx))
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, initialReplacementDuration),
			).NotTo(HaveOccurred())
		})

		When("automatic replacements are disabled", func() {
			BeforeEach(func(ctx SpecContext) {
				Expect(
					fdbCluster.SetAutoReplacementsWithWait(ctx, false, 10*time.Hour, false),
				).NotTo(HaveOccurred())
			})

			It("should not remove the Pod as long as it is unschedulable", func(ctx SpecContext) {
				log.Println(
					"Make sure process group",
					processGroupID,
					"is stuck in Pending state with Pod",
					podName,
				)
				// Make sure the Pod is stuck in pending for 2 minutes
				Consistently(func() corev1.PodPhase {
					return fdbCluster.GetPod(ctx, podName).Status.Phase
				}).WithTimeout(2 * time.Minute).WithPolling(15 * time.Second).Should(Equal(corev1.PodPending))
			})
		})

		When("automatic replacements are enabled", func() {
			BeforeEach(func(ctx SpecContext) {
				Expect(
					fdbCluster.SetAutoReplacementsWithWait(ctx, true, 1*time.Minute, false),
				).NotTo(HaveOccurred())
			})

			It("should remove the Pod", func(ctx SpecContext) {
				log.Println(
					"Make sure process group",
					processGroupID,
					"gets replaced with Pod",
					podName,
				)
				// Make sure the process group is removed after some time.
				Eventually(func() *fdbv1beta2.ProcessGroupStatus {
					return fdbv1beta2.FindProcessGroupByID(
						fdbCluster.GetCluster(ctx).Status.ProcessGroups,
						processGroupID,
					)
				}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(BeNil())

				// Make sure the Pod is actually deleted after some time.
				Eventually(func() bool {
					return fdbCluster.CheckPodIsDeleted(ctx, podName)
				}).WithTimeout(2 * time.Minute).WithPolling(15 * time.Second).Should(BeTrue())
			})
		})
	})

	// this test took ~8min to run for me, so I think it is best to just have the one test
	When(
		"replacing Pods due to securityContext changes (General spec change = log + stateless)",
		func() {
			var podsNotToReplace, podsToReplace []string
			var originalPodSpec, modifiedPodSpec, originalStoragePodSpec *corev1.PodSpec
			var initialPodUpdateStrategy fdbv1beta2.PodUpdateStrategy

			BeforeEach(func(ctx SpecContext) {
				originalPodSpec = fdbCluster.GetPodTemplateSpec(fdbv1beta2.ProcessClassGeneral)
				originalStoragePodSpec = fdbCluster.GetPodTemplateSpec(
					fdbv1beta2.ProcessClassStorage,
				)
				Expect(originalPodSpec).NotTo(BeNil())
				modifiedPodSpec = originalPodSpec.DeepCopy()
				Expect(modifiedPodSpec.SecurityContext).NotTo(BeNil())
				if originalPodSpec.SecurityContext.FSGroupChangePolicy != nil {
					Expect(
						*originalPodSpec.SecurityContext.FSGroupChangePolicy,
					).NotTo(Equal(corev1.FSGroupChangeOnRootMismatch))
				}
				modifiedPodSpec.SecurityContext.FSGroupChangePolicy = &[]corev1.PodFSGroupChangePolicy{corev1.FSGroupChangeOnRootMismatch}[0]
				for _, logPod := range fdbCluster.GetLogPods(ctx).Items {
					podsToReplace = append(podsToReplace, logPod.Name)
				}
				for _, statelessPod := range fdbCluster.GetStatelessPods(ctx).Items {
					podsToReplace = append(podsToReplace, statelessPod.Name)
				}
				for _, storagePod := range fdbCluster.GetStoragePods(ctx).Items {
					podsToReplace = append(podsToReplace, storagePod.Name)
				}
				// if we do not set the PodUpdateStrategy to delete, then the pods will get replaced for the spec change,
				// meaning we cannot test the security context change on non-storage pods unless we use PodUpdateStrategyDelete
				// (and storage pod use would make the test take ~5min longer)
				spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
				initialPodUpdateStrategy = spec.AutomationOptions.PodUpdateStrategy
				spec.AutomationOptions.PodUpdateStrategy = fdbv1beta2.PodUpdateStrategyDelete
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(
					fdbCluster.SetPodTemplateSpec(ctx,
						fdbv1beta2.ProcessClassGeneral,
						modifiedPodSpec,
						false,
					),
				).NotTo(HaveOccurred())
			})

			AfterEach(func(ctx SpecContext) {
				spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
				spec.AutomationOptions.PodUpdateStrategy = initialPodUpdateStrategy
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(
					fdbCluster.SetPodTemplateSpec(ctx,
						fdbv1beta2.ProcessClassGeneral,
						originalPodSpec,
						true,
					),
				).NotTo(HaveOccurred())
			})

			It(
				"should replace all the log pods (which had the securityContext change)",
				func(ctx SpecContext) {
					lastForcedReconciliationTime := time.Now()
					forceReconcileDuration := 4 * time.Minute
					Eventually(func(g Gomega) {
						// Force a reconcile if needed to make sure we speed up the reconciliation if needed.
						if time.Since(lastForcedReconciliationTime) >= forceReconcileDuration {
							fdbCluster.ForceReconcile(ctx)
							lastForcedReconciliationTime = time.Now()
						}

						// check that we replaced the pods we should have and did not replace others
						currentPods := fdbCluster.GetPodsNames(ctx)
						g.Expect(currentPods).NotTo(ContainElements(podsToReplace))
						g.Expect(currentPods).To(ContainElements(podsNotToReplace))
						// check that General template pods (Log + Stateless) are replaced with the new security context
						logPods := fdbCluster.GetLogPods(ctx)
						for _, pod := range logPods.Items {
							g.Expect(pod.Spec.SecurityContext.FSGroupChangePolicy).ToNot(BeNil())
							g.Expect(*pod.Spec.SecurityContext.FSGroupChangePolicy).
								To(Equal(corev1.FSGroupChangeOnRootMismatch))
						}
						statelessPods := fdbCluster.GetStatelessPods(ctx)
						for _, pod := range statelessPods.Items {
							g.Expect(pod.Spec.SecurityContext.FSGroupChangePolicy).ToNot(BeNil())
							g.Expect(*pod.Spec.SecurityContext.FSGroupChangePolicy).
								To(Equal(corev1.FSGroupChangeOnRootMismatch))
						}
						// ensure that we only changed pods that are expected to be changed (i.e. don't touch storage)
						storagePods := fdbCluster.GetStoragePods(ctx)
						for _, pod := range storagePods.Items {
							g.Expect(pod.Spec.SecurityContext).
								To(Equal(originalStoragePodSpec.SecurityContext))
						}
					}).WithTimeout(15 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
				},
			)
		},
	)

	// TODO (johscheuer): enable this test once the CI cluster's CRD supports includePodTemplateGenerationLabel.
	PWhen("the pod template generation label is enabled", func() {
		var initialSetting *bool
		var originalStorageNames map[string]bool
		var podToReplace corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			// Enabling the opt-in label does not relabel running pods, so we
			// recreate a single storage pod below so it gets stamped.
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			initialSetting = spec.LabelConfig.IncludePodTemplateGenerationLabel
			spec.LabelConfig.IncludePodTemplateGenerationLabel = new(true)
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

			storagePods := fdbCluster.GetStoragePods(ctx)
			Expect(storagePods.Items).NotTo(BeEmpty())
			originalStorageNames = make(map[string]bool, len(storagePods.Items))
			for _, pod := range storagePods.Items {
				originalStorageNames[pod.Name] = true
			}

			// Recreate a single storage pod so it is stamped with the label
			// while the remaining storage pods and all log pods survive
			// unlabeled, exercising the transitional mixed state.
			podToReplace = storagePods.Items[0]
			fdbCluster.ReplacePod(ctx, podToReplace, false)
		})

		AfterEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.LabelConfig.IncludePodTemplateGenerationLabel = initialSetting
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		It(
			"should stamp recreated pods with the generation label but leave surviving pods untouched",
			func(ctx SpecContext) {
				// Apply the same pod template defaults as the reconciler without changing the cached cluster.
				cluster := fdbCluster.GetCluster(ctx).DeepCopy()
				Expect(internal.NormalizeClusterSpec(cluster, internal.DeprecationOptions{})).
					To(Succeed())
				expectedHash, err := internal.GetPodGenerationHash(
					cluster,
					fdbv1beta2.ProcessClassStorage,
				)
				Expect(err).NotTo(HaveOccurred())

				lastForcedReconciliationTime := time.Now()
				forceReconcileDuration := 4 * time.Minute
				Eventually(func(g Gomega) {
					// Force a reconcile periodically to speed up the replacement.
					if time.Since(lastForcedReconciliationTime) >= forceReconcileDuration {
						fdbCluster.ForceReconcile(ctx)
						lastForcedReconciliationTime = time.Now()
					}

					// The replaced pod must be gone.
					g.Expect(fdbCluster.GetPodsNames(ctx)).
						NotTo(ContainElement(podToReplace.Name))

					// A newly created storage pod (not in the original set) must
					// carry the class-scoped hash, while storage pods that survived
					// must not have the label.
					var sawRecreatedPod bool
					for _, pod := range fdbCluster.GetStoragePods(ctx).Items {
						if originalStorageNames[pod.Name] {
							g.Expect(pod.Labels).
								NotTo(HaveKey(fdbv1beta2.PodTemplateGenerationLabel))
							continue
						}
						sawRecreatedPod = true
						g.Expect(pod.Labels).
							To(HaveKeyWithValue(fdbv1beta2.PodTemplateGenerationLabel, expectedHash))
					}
					g.Expect(sawRecreatedPod).To(BeTrue())

					// Log pods were never recreated, so they must not have gained
					// the label; it is never patched onto a surviving pod.
					for _, pod := range fdbCluster.GetLogPods(ctx).Items {
						g.Expect(pod.Labels).
							NotTo(HaveKey(fdbv1beta2.PodTemplateGenerationLabel))
					}
				}).WithTimeout(15 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
			},
		)
	})

	// This test is pending, as all Pods will be restarted at the same time, which will lead to unavailability without
	// using DNS.
	PWhen("crash looping the sidecar for all Pods", func() {
		BeforeEach(func(ctx SpecContext) {
			availabilityCheck = false
			fdbCluster.SetCrashLoopContainers(ctx, []fdbv1beta2.CrashLoopContainerObject{
				{
					ContainerName: fdbv1beta2.SidecarContainerName,
					Targets:       []fdbv1beta2.ProcessGroupID{"*"},
				},
			}, false)
		})

		AfterEach(func(ctx SpecContext) {
			fdbCluster.SetCrashLoopContainers(ctx, nil, true)

			Eventually(func() bool {
				allCrashLooping := true
				for _, pod := range fdbCluster.GetPods(ctx).Items {
					for _, container := range pod.Spec.Containers {
						if container.Name == fdbv1beta2.SidecarContainerName {
							if allCrashLooping {
								allCrashLooping = container.Args[0] != "crash-loop"
							}
						}
					}
				}

				return allCrashLooping
			}).WithPolling(4 * time.Second).WithTimeout(2 * time.Minute).MustPassRepeatedly(10).Should(BeTrue())
		})

		It("should set all sidecar containers into crash looping state", func(ctx SpecContext) {
			Eventually(func() bool {
				allCrashLooping := true
				for _, pod := range fdbCluster.GetPods(ctx).Items {
					for _, container := range pod.Spec.Containers {
						if container.Name == fdbv1beta2.SidecarContainerName {
							if allCrashLooping {
								allCrashLooping = container.Args[0] == "crash-loop"
							}
						}
					}
				}

				return allCrashLooping
			}).WithPolling(4 * time.Second).WithTimeout(2 * time.Minute).MustPassRepeatedly(10).Should(BeTrue())
		})
	})

	When("a process is excluded without being marked for removal", func() {
		var initialReplaceTime time.Duration
		var pod *corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			availabilityCheck = false
			initialReplaceTime = time.Duration(ptr.Deref(
				fdbCluster.GetClusterSpec(
					ctx,
				).AutomationOptions.Replacements.FailureDetectionTimeSeconds,
				90,
			)) * time.Second
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, 30*time.Second),
			).ShouldNot(HaveOccurred())

			pod = factory.ChooseRandomPod(fdbCluster.GetStatelessPods(ctx))
			log.Printf("exclude Pod: %s", pod.Name)
			Expect(pod.Status.PodIP).NotTo(BeEmpty())
			_, _ = fdbCluster.RunFdbCliCommandInOperator(ctx,
				fmt.Sprintf("exclude %s", pod.Status.PodIP),
				false,
				30,
			)
			// Make sure we trigger a reconciliation to speed up the exclusion detection.
			fdbCluster.ForceReconcile(ctx)
		})

		It("should replace the excluded Pod", func(ctx SpecContext) {
			log.Printf("waiting for pod removal: %s", pod.Name)
			fdbCluster.WaitForPodRemoval(ctx, pod)
			exists, err := factory.DoesPodExist(ctx, *pod)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(exists).To(BeFalse())
		})

		AfterEach(func(ctx SpecContext) {
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, initialReplaceTime),
			).ShouldNot(HaveOccurred())
		})
	})

	When("a process is in the maintenance zone", func() {
		var initialReplaceTime time.Duration

		var exp *fixtures.ChaosMeshExperiment
		var targetProcessGroup *fdbv1beta2.ProcessGroupStatus

		BeforeEach(func(ctx SpecContext) {
			availabilityCheck = false
			initialReplaceTime = time.Duration(ptr.Deref(
				fdbCluster.GetClusterSpec(
					ctx,
				).AutomationOptions.Replacements.FailureDetectionTimeSeconds,
				90,
			)) * time.Second
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, 30*time.Second),
			).ShouldNot(HaveOccurred())
			for _, processGroup := range fdbCluster.GetCachedCluster().Status.ProcessGroups {
				if processGroup.ProcessClass != fdbv1beta2.ProcessClassStorage {
					continue
				}

				targetProcessGroup = processGroup
				break
			}

			log.Println("targeted process group:", targetProcessGroup.ProcessGroupID)
			_, _ = fdbCluster.RunFdbCliCommandInOperator(ctx,
				fmt.Sprintf("maintenance on %s 600", targetProcessGroup.FaultDomain),
				false,
				30,
			)

			// Partition the Pod from the rest of the FoundationDB cluster.
			pod := fdbCluster.GetPod(
				ctx,
				targetProcessGroup.GetPodName(fdbCluster.GetCachedCluster()),
			)
			exp = factory.InjectPartitionBetween(
				ctx,
				fixtures.PodSelector(pod),
				chaosmesh.PodSelectorSpec{
					GenericSelectorSpec: chaosmesh.GenericSelectorSpec{
						Namespaces:     []string{pod.Namespace},
						LabelSelectors: fdbCluster.GetCachedCluster().GetMatchLabels(),
					},
				},
			)

			// Make sure the operator notices that the process is not reporting
			fdbCluster.ForceReconcile(ctx)
		})

		It("should not replace the process group", func(ctx SpecContext) {
			Consistently(func() bool {
				for _, processGroup := range fdbCluster.GetCluster(ctx).Status.ProcessGroups {
					if processGroup.ProcessGroupID != targetProcessGroup.ProcessGroupID {
						continue
					}

					return processGroup.IsMarkedForRemoval()
				}

				return true
			}).WithTimeout(2 * time.Minute).WithPolling(1 * time.Second).Should(BeFalse())
		})

		AfterEach(func(ctx SpecContext) {
			factory.DeleteChaosMeshExperiment(ctx, exp)
			// First reset the maintenance zone. Otherwise the reconciliation will be blocked until the maintenance mode
			// is timed out because the update status reconciler will skip process groups under the maintenance zone to
			// prevent misleading condition changes.
			fdbCluster.RunFdbCliCommandInOperator(ctx, "maintenance off", false, 30)
			Expect(
				fdbCluster.SetAutoReplacements(ctx, true, initialReplaceTime),
			).ShouldNot(HaveOccurred())

		})
	})

	When("using proxies instead of grv and commit proxies", func() {
		var originalRoleCounts fdbv1beta2.RoleCounts

		BeforeEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			originalRoleCounts = spec.DatabaseConfiguration.RoleCounts
			spec.DatabaseConfiguration.Proxies = spec.DatabaseConfiguration.GrvProxies + spec.DatabaseConfiguration.CommitProxies
			// Reset the more specific GRV and Commit proxy count.
			spec.DatabaseConfiguration.GrvProxies = 0
			spec.DatabaseConfiguration.CommitProxies = 0

			fmt.Println(
				"Original:",
				fixtures.ToJSON(originalRoleCounts),
				"new roleCounts:",
				fixtures.ToJSON(spec.DatabaseConfiguration.RoleCounts),
			)
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
		})

		AfterEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.DatabaseConfiguration.RoleCounts = originalRoleCounts
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
		})

		It(
			"should configure the database to run with GRV and commit proxies but keep the proxies in the status field of the FoundationDB resource",
			func(ctx SpecContext) {
				// Make sure GRV and commit proxies are configured.
				status := fdbCluster.GetStatus(ctx)
				Expect(
					status.Cluster.DatabaseConfiguration.CommitProxies,
				).To(BeNumerically(">", 0))
				Expect(
					status.Cluster.DatabaseConfiguration.GrvProxies,
				).To(BeNumerically(">", 0))
				Expect(status.Cluster.DatabaseConfiguration.Proxies).NotTo(BeZero())

				fmt.Println(
					"Status configuration:",
					fixtures.ToJSON(status.Cluster.DatabaseConfiguration),
				)
				// Verify the FoundationDB Cluster resource
				cluster := fdbCluster.GetCluster(ctx)
				// Make sure that the spec of the FoundationDB resource only has proxies defined.
				Expect(cluster.Spec.DatabaseConfiguration.GrvProxies).To(BeZero())
				Expect(cluster.Spec.DatabaseConfiguration.CommitProxies).To(BeZero())
				Expect(cluster.Spec.DatabaseConfiguration.Proxies).NotTo(BeZero())
				// Make sure that the status of the FoundationDB resource only has proxies defined.
				Expect(cluster.Status.DatabaseConfiguration.GrvProxies).To(BeZero())
				Expect(cluster.Status.DatabaseConfiguration.CommitProxies).To(BeZero())
				Expect(cluster.Status.DatabaseConfiguration.Proxies).NotTo(BeZero())
			},
		)
	})

	When("adding and removing a test process", func() {
		BeforeEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.ProcessCounts.Test = 1
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
		})

		AfterEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.ProcessCounts.Test = 0
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.WaitForReconciliation(ctx)).NotTo(HaveOccurred())
		})

		It("should create the test Pod", func(ctx SpecContext) {
			Eventually(func(g Gomega) bool {
				for _, processGroup := range fdbCluster.GetCluster(ctx).Status.ProcessGroups {
					if processGroup.ProcessClass != fdbv1beta2.ProcessClassTest {
						continue
					}

					g.Expect(processGroup.ProcessGroupConditions).To(BeZero())
				}

				return true
			}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(BeTrue())

			// Make sure the Pod is running
			var podName string
			for _, processGroup := range fdbCluster.GetCachedCluster().Status.ProcessGroups {
				if processGroup.ProcessClass != fdbv1beta2.ProcessClassTest {
					continue
				}

				podName = processGroup.GetPodName(fdbCluster.GetCachedCluster())
			}

			Expect(podName).NotTo(BeEmpty())
			Eventually(func() corev1.PodPhase {
				return fdbCluster.GetPod(ctx, podName).Status.Phase
			}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(Equal(corev1.PodRunning))

			Eventually(func() int {
				var count int
				processes := fdbCluster.GetStatus(ctx).Cluster.Processes
				for _, process := range processes {
					if process.ProcessClass != fdbv1beta2.ProcessClassTest {
						continue
					}

					count++
				}

				return count
			}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(BeNumerically("==", 1))
		})
	})

	When("the operator is allowed to reset the maintenance zone", func() {
		var faultDomain fdbv1beta2.FaultDomain
		var pickedProcessGroup *fdbv1beta2.ProcessGroupStatus

		BeforeEach(func(ctx SpecContext) {
			cluster := fdbCluster.GetCluster(ctx)
			spec := cluster.Spec.DeepCopy()
			// TODO (johscheuer): Once the new CRD is available change this to ResetMaintenanceMode.
			spec.AutomationOptions.MaintenanceModeOptions.UseMaintenanceModeChecker = new(
				true,
			)
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

			for _, processGroup := range cluster.Status.ProcessGroups {
				if processGroup.ProcessClass != fdbv1beta2.ProcessClassStorage {
					continue
				}

				pickedProcessGroup = processGroup
				break
			}

			Expect(pickedProcessGroup).NotTo(BeNil())
			faultDomain = pickedProcessGroup.FaultDomain

			key := cluster.GetMaintenancePrefix() + "/" + string(pickedProcessGroup.ProcessGroupID)
			Eventually(func(g Gomega) error {
				timestampByteBuffer := new(bytes.Buffer)
				g.Expect(binary.Write(timestampByteBuffer, binary.LittleEndian, time.Now().Unix())).
					NotTo(HaveOccurred())
				g.Expect(timestampByteBuffer.Bytes()).NotTo(BeEmpty())
				cmd := fmt.Sprintf(
					"writemode on; option on ACCESS_SYSTEM_KEYS; set %s %s",
					fixtures.FdbPrintable([]byte(key)),
					fixtures.FdbHexString(timestampByteBuffer.Bytes()),
				)
				_, _, err := fdbCluster.RunFdbCliCommandInOperatorWithoutRetry(ctx, cmd, true, 20)

				return err
			}).WithTimeout(5 * time.Minute).WithPolling(15 * time.Second).ShouldNot(HaveOccurred())

			command := fmt.Sprintf("maintenance on %s %s", pickedProcessGroup.FaultDomain, "3600")
			_, _ = fdbCluster.RunFdbCliCommandInOperator(ctx, command, false, 20)
		})

		It("should reset the maintenance mode once the Pod was restarted", func(ctx SpecContext) {
			// Make sure the operator sees the maintenance mode.
			fdbCluster.ForceReconcile(ctx)
			// Make sure the maintenance mode is not reset until the Pod is recreated
			Consistently(func() fdbv1beta2.FaultDomain {
				return fdbCluster.GetStatus(ctx).Cluster.MaintenanceZone
			}).WithTimeout(1 * time.Minute).WithPolling(2 * time.Second).Should(Equal(faultDomain))

			podName := pickedProcessGroup.GetPodName(fdbCluster.GetCluster(ctx))
			log.Println("Delete Pod", podName)
			factory.DeletePod(ctx, fdbCluster.GetPod(ctx, podName))

			lastForceReconcile := time.Now()
			// Make sure the maintenance mode is reset
			Eventually(func() fdbv1beta2.FaultDomain {
				// Make sure we speed up the reconciliation and allow the operator to remove the maintenance mode.
				if time.Since(lastForceReconcile) > 1*time.Minute {
					fdbCluster.ForceReconcile(ctx)
					lastForceReconcile = time.Now()
				}
				return fdbCluster.GetStatus(ctx).Cluster.MaintenanceZone
			}).WithTimeout(10 * time.Minute).WithPolling(2 * time.Second).MustPassRepeatedly(10).Should(Equal(fdbv1beta2.FaultDomain("")))
		})

		AfterEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			// TODO (johscheuer): Once the new CRD is available change this to ResetMaintenanceMode.
			spec.AutomationOptions.MaintenanceModeOptions.UseMaintenanceModeChecker = new(
				false,
			)
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
		})
	})

	When("setting a locality that is using an environment variable", func() {
		var initialGeneralCustomParameters fdbv1beta2.FoundationDBCustomParameters

		BeforeEach(func(ctx SpecContext) {
			// Disable the availability check to prevent flaky tests if the small cluster takes longer to be restarted
			availabilityCheck = false
			initialGeneralCustomParameters = fdbCluster.GetCustomParameters(
				fdbv1beta2.ProcessClassGeneral,
			)

			newGeneralCustomParameters := append(
				initialGeneralCustomParameters,
				"locality_testing=$FDB_INSTANCE_ID",
			)

			Expect(
				fdbCluster.SetCustomParameters(ctx,
					map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
						fdbv1beta2.ProcessClassGeneral: newGeneralCustomParameters,
					},
					false,
				),
			).NotTo(HaveOccurred())
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassGeneral: initialGeneralCustomParameters,
				},
				true,
			)).NotTo(HaveOccurred())
		})

		It(
			"should update the locality with the substituted environment variable",
			func(ctx SpecContext) {
				localityKey := "testing"
				Eventually(func(g Gomega) bool {
					for _, process := range fdbCluster.GetStatus(ctx).Cluster.Processes {
						// We change the knob only for stateless processes.
						if process.ProcessClass != fdbv1beta2.ProcessClassStateless {
							continue
						}

						g.Expect(process.Locality).NotTo(BeEmpty())
						g.Expect(process.Locality).To(HaveKey(localityKey))
						g.Expect(process.Locality).To(HaveKey(fdbv1beta2.FDBLocalityInstanceIDKey))
						g.Expect(process.Locality[localityKey]).
							To(Equal(process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey]))
					}

					return true
				}).WithTimeout(5 * time.Minute).WithPolling(5 * time.Second).Should(BeTrue())
			},
		)
	})

	When("a FDB pod is partitioned from the Kubernetes API", func() {
		var selectedPod corev1.Pod
		var initialConfiguration string
		var exp *fixtures.ChaosMeshExperiment
		var initialCustomParameters fdbv1beta2.FoundationDBCustomParameters
		var initialRestarts int

		BeforeEach(func(ctx SpecContext) {
			// If we are not using the unified image, we can skip this test.
			if !fdbCluster.GetCluster(ctx).UseUnifiedImage() {
				Skip("The sidecar image doesn't require connectivity to the Kubernetes API")
			}

			if !factory.ChaosTestsEnabled() {
				Skip("Chaos tests are skipped for the operator")
			}

			selectedPod = factory.RandomPickOnePod(fdbCluster.GetStoragePods(ctx).Items)
			for _, status := range selectedPod.Status.ContainerStatuses {
				initialRestarts += int(status.RestartCount)
			}

			initialConfiguration = selectedPod.Annotations[api.CurrentConfigurationAnnotation]

			var kubernetesServiceHost string
			Eventually(func(g Gomega) error {
				std, _, err := factory.ExecuteCmdOnPod(ctx,
					&selectedPod,
					fdbv1beta2.MainContainerName,
					"printenv KUBERNETES_SERVICE_HOST",
					false,
				)

				g.Expect(std).NotTo(BeEmpty())
				kubernetesServiceHost = strings.TrimSpace(std)

				return err
			}, 5*time.Minute).ShouldNot(HaveOccurred())

			exp = factory.InjectPartitionWithExternalTargets(ctx,
				fixtures.PodSelector(&selectedPod),
				[]string{kubernetesServiceHost},
			)
			// Make sure that the partition takes effect.
			Eventually(func() error {
				_, _, err := factory.ExecuteCmdOnPod(ctx,
					&selectedPod,
					fdbv1beta2.MainContainerName,
					fmt.Sprintf("nc -vz -w 2 %s 443", kubernetesServiceHost),
					false,
				)

				return err
			}).WithTimeout(2 * time.Minute).WithPolling(1 * time.Second).Should(HaveOccurred())

			// Rollout a new knob to check the behaviour in such a case.
			initialCustomParameters = fdbCluster.GetCustomParameters(
				fdbv1beta2.ProcessClassStorage,
			)
			Expect(
				fdbCluster.SetCustomParameters(ctx,
					map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
						fdbv1beta2.ProcessClassStorage: append(
							initialCustomParameters,
							"knob_max_trace_lines=1000000",
						),
					},
					false,
				),
			).NotTo(HaveOccurred())
		})

		It("should keep the pod up and running", func(ctx SpecContext) {
			selectedProcessGroupID := fixtures.GetProcessGroupID(selectedPod)
			// Make sure the partitioned Pod is not able to update its annotation.
			Eventually(func() *int64 {
				for _, processGroup := range fdbCluster.GetCluster(ctx).Status.ProcessGroups {
					if processGroup.ProcessGroupID != selectedProcessGroupID {
						continue
					}

					return processGroup.GetConditionTime(fdbv1beta2.IncorrectConfigMap)
				}

				return nil
			}).WithTimeout(5 * time.Minute).WithPolling(1 * time.Second).MustPassRepeatedly(10).ShouldNot(BeNil())

			expectedStorageServersPerPod := fdbCluster.GetCluster(ctx).GetStorageServersPerPod()
			// Make sure the processes are still reporting the whole time.
			Consistently(func() int {
				status := fdbCluster.GetStatus(ctx)

				var runningProcesses int
				for _, process := range status.Cluster.Processes {
					if process.Locality[fdbv1beta2.FDBLocalityInstanceIDKey] != string(
						selectedProcessGroupID,
					) {
						continue
					}

					runningProcesses++
				}

				return runningProcesses
			}).WithTimeout(1 * time.Minute).WithPolling(5 * time.Second).Should(BeNumerically("==", expectedStorageServersPerPod))

			// Make sure the Pod was not restarted because of the partition.
			pod, err := factory.GetPod(ctx, fdbCluster.Namespace(), selectedPod.Name)
			Expect(err).NotTo(HaveOccurred())

			var restarts int
			for _, status := range pod.Status.ContainerStatuses {
				restarts += int(status.RestartCount)
			}

			Expect(restarts).To(BeNumerically("==", initialRestarts))

			// Restart all the processes, to ensure they are running with the expected parameters.
			stdout, stderr, err := fdbCluster.RunFdbCliCommandInOperatorWithoutRetry(ctx,
				"kill; kill all; sleep 10",
				true,
				60,
			)
			log.Println("stdout", stdout, "stderr", stderr, "err", err)

			// Delete the partition, this allows the partitioned Pod to update its annotations again.
			factory.DeleteChaosMeshExperiment(ctx, exp)

			fdbCluster.ForceReconcile(ctx)

			// Ensure the partitioned Pod was able to update its annotations.
			Eventually(func() string {
				return fdbCluster.GetPod(ctx, selectedPod.Name).Annotations[api.CurrentConfigurationAnnotation]
			}).WithTimeout(10 * time.Minute).WithPolling(1 * time.Second).ShouldNot(Equal(initialConfiguration))
		})

		AfterEach(func(ctx SpecContext) {
			factory.DeleteChaosMeshExperiment(ctx, exp)
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassStorage: initialCustomParameters,
				},
				true,
			)).NotTo(HaveOccurred())
		})
	})

	When("enabling the node watch feature", func() {
		var initialParameters fdbv1beta2.FoundationDBCustomParameters

		BeforeEach(func(ctx SpecContext) {
			// If we are not using the unified image, we can skip this test.
			if !fdbCluster.GetCluster(ctx).UseUnifiedImage() {
				Skip("The sidecar image doesn't support reading node labels")
			}

			// Enable the node watch feature.
			spec := fdbCluster.GetPodTemplateSpec(fdbv1beta2.ProcessClassStorage)
			for idx, container := range spec.Containers {
				if container.Name != fdbv1beta2.MainContainerName {
					continue
				}

				var hasEnv bool
				for envIdx, env := range container.Env {
					if env.Name != "ENABLE_NODE_WATCH" {
						continue
					}

					if env.Value != "true" {
						spec.Containers[idx].Env[envIdx].Value = "true"
						spec.Containers[idx].Env[envIdx].ValueFrom = nil
					}

					hasEnv = true
				}

				if !hasEnv {
					spec.Containers[idx].Env = append(container.Env, corev1.EnvVar{
						Name:  "ENABLE_NODE_WATCH",
						Value: "true",
					})
				}
			}

			Expect(
				fdbCluster.SetPodTemplateSpec(ctx, fdbv1beta2.ProcessClassStorage, spec, true),
			).NotTo(HaveOccurred())
		})

		It("should have enabled the node watch feature on all Pods", func(ctx SpecContext) {
			initialParameters = fdbCluster.GetCustomParameters(
				fdbv1beta2.ProcessClassStorage,
			)

			// Update the storage processes to have the new locality.
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassStorage: append(
						initialParameters,
						"locality_os=$NODE_LABEL_KUBERNETES_IO_OS",
					),
				},
				true,
			)).NotTo(HaveOccurred())

			Eventually(func(g Gomega) bool {
				status := fdbCluster.GetStatus(ctx)
				for _, process := range status.Cluster.Processes {
					if process.ProcessClass != fdbv1beta2.ProcessClassStorage {
						continue
					}
					log.Println(process.Locality)
					g.Expect(process.Locality).To(HaveKey("os"))
				}

				return true
			})
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassStorage: initialParameters,
				},
				true,
			)).NotTo(HaveOccurred())
		})
	})

	When("the Pod is set into isolate mode", func() {
		var isolatedPod corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			// If we are not using the unified image, we can skip this test.
			if !fdbCluster.GetCluster(ctx).UseUnifiedImage() {
				Skip("The sidecar image doesn't support reading node labels")
			}

			isolatedPod = factory.RandomPickOnePod(fdbCluster.GetStatelessPods(ctx).Items)
			isolatedPod.Annotations[fdbv1beta2.IsolateProcessGroupAnnotation] = "true"
			Expect(
				factory.GetControllerRuntimeClient().Update(ctx, &isolatedPod),
			).NotTo(HaveOccurred())
			fdbCluster.ReplacePod(ctx, isolatedPod, false)
		})

		It("should shutdown the fdbserver processes of this Pod", func(ctx SpecContext) {
			processGroupID := string(fixtures.GetProcessGroupID(isolatedPod))
			// Make sure the process is not reporting to the cluster.
			Eventually(func(g Gomega) bool {
				status := fdbCluster.GetStatus(ctx)
				for _, process := range status.Cluster.Processes {
					if process.ProcessClass != fdbv1beta2.ProcessClassStateless {
						continue
					}

					g.Expect(process.Locality).
						NotTo(HaveKeyWithValue(fdbv1beta2.FDBLocalityInstanceIDKey, processGroupID))
				}

				return true
			}).WithTimeout(2 * time.Minute).WithPolling(1 * time.Second).Should(BeTrue())

			Consistently(func(g Gomega) *metav1.Time {
				pod, err := factory.GetPod(ctx, isolatedPod.Namespace, isolatedPod.Name)
				g.Expect(err).NotTo(HaveOccurred())

				return pod.DeletionTimestamp
			}).WithTimeout(1 * time.Minute).WithPolling(1 * time.Second).Should(BeNil())
		})

		AfterEach(func(ctx SpecContext) {
			pod := &corev1.Pod{}
			Expect(
				factory.GetControllerRuntimeClient().
					Get(ctx, ctrlClient.ObjectKey{Name: isolatedPod.Name, Namespace: isolatedPod.Namespace}, pod),
			).NotTo(HaveOccurred())
			pod.Annotations[fdbv1beta2.IsolateProcessGroupAnnotation] = "false"
			Expect(
				factory.GetControllerRuntimeClient().Update(ctx, pod),
			).NotTo(HaveOccurred())
		})
	})

	When("a new knob for storage servers is rolled out to the cluster", func() {
		var initialCustomParameters fdbv1beta2.FoundationDBCustomParameters

		BeforeEach(func(ctx SpecContext) {
			initialCustomParameters = fdbCluster.GetCustomParameters(
				fdbv1beta2.ProcessClassStorage,
			)

			Expect(
				fdbCluster.SetCustomParameters(ctx,
					map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
						fdbv1beta2.ProcessClassStorage: append(
							initialCustomParameters,
							"knob_read_sampling_enabled=true",
						),
					},
					false,
				),
			).NotTo(HaveOccurred())
		})

		AfterEach(func(ctx SpecContext) {
			Expect(fdbCluster.SetCustomParameters(ctx,
				map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
					fdbv1beta2.ProcessClassStorage: initialCustomParameters,
				},
				true,
			)).NotTo(HaveOccurred())
		})

		It(
			"should update the locality with the substituted environment variable",
			func(ctx SpecContext) {
				Eventually(func(g Gomega) bool {
					for _, process := range fdbCluster.GetStatus(ctx).Cluster.Processes {
						// We change the knob only for storage processes.
						if process.ProcessClass != fdbv1beta2.ProcessClassStorage {
							continue
						}

						g.Expect(process.CommandLine).
							To(ContainSubstring("knob_read_sampling_enabled"))
					}

					return true
				}).WithTimeout(5 * time.Minute).WithPolling(5 * time.Second).Should(BeTrue())
			},
		)
	})

	When("a process is marked for removal and was excluded", func() {
		var pickedProcessGroupID fdbv1beta2.ProcessGroupID
		var initialExclusionTimestamp *metav1.Time
		var pickedPod corev1.Pod

		BeforeEach(func(ctx SpecContext) {
			pickedPod = factory.RandomPickOnePod(fdbCluster.GetStatelessPods(ctx).Items)
			pickedProcessGroupID = fixtures.GetProcessGroupID(pickedPod)
			log.Println(
				"pickedProcessGroupID",
				pickedProcessGroupID,
				"pickedPod",
				pickedPod.Status.PodIP,
			)

			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.AutomationOptions.RemovalMode = fdbv1beta2.PodUpdateModeNone
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

			fdbCluster.ReplacePod(ctx, pickedPod, false)
			var pickedProcessGroup *fdbv1beta2.ProcessGroupStatus
			Expect(
				fdbCluster.WaitUntilWithForceReconcile(ctx,
					1,
					900,
					func(cluster *fdbv1beta2.FoundationDBCluster) bool {
						for _, processGroup := range cluster.Status.ProcessGroups {
							if processGroup.ProcessGroupID != pickedProcessGroupID {
								continue
							}

							initialExclusionTimestamp = processGroup.ExclusionTimestamp
							pickedProcessGroup = processGroup
							break
						}

						log.Println("initialExclusionTimestamp", initialExclusionTimestamp)
						return initialExclusionTimestamp != nil
					},
				),
			).NotTo(HaveOccurred(), "process group is missing the exclusion timestamp")

			var excludedServer fdbv1beta2.ExcludedServers
			if fdbCluster.GetCluster(ctx).UseLocalitiesForExclusion() {
				Expect(pickedProcessGroup).NotTo(BeNil())
				excludedServer = fdbv1beta2.ExcludedServers{
					Locality: pickedProcessGroup.GetExclusionString(),
				}
			} else {
				excludedServer = fdbv1beta2.ExcludedServers{Address: pickedPod.Status.PodIP}
			}

			// Ensure that the IP is excluded
			Expect(
				fdbCluster.GetStatus(ctx).Cluster.DatabaseConfiguration.ExcludedServers,
			).To(ContainElements(excludedServer))
		})

		AfterEach(func(ctx SpecContext) {
			spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
			spec.AutomationOptions.RemovalMode = fdbv1beta2.PodUpdateModeZone
			fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
			Expect(fdbCluster.ClearProcessGroupsToRemove(ctx)).NotTo(HaveOccurred())
		})

		When("the process gets included again", func() {
			BeforeEach(func(ctx SpecContext) {
				fdbCluster.RunFdbCliCommandInOperator(ctx, "include all", false, 60)
			})

			It("should be excluded a second time", func(ctx SpecContext) {
				var newExclusionTimestamp *metav1.Time

				Expect(
					fdbCluster.WaitUntilWithForceReconcile(ctx,
						1,
						900,
						func(cluster *fdbv1beta2.FoundationDBCluster) bool {
							for _, processGroup := range cluster.Status.ProcessGroups {
								if processGroup.ProcessGroupID != pickedProcessGroupID {
									continue
								}

								newExclusionTimestamp = processGroup.ExclusionTimestamp
								log.Println("ProcessGroup:", processGroup.String())
								break
							}

							return newExclusionTimestamp != nil &&
								!newExclusionTimestamp.Equal(initialExclusionTimestamp)
						},
					),
				).NotTo(HaveOccurred(), "process group is missing the exclusion timestamp")
				Expect(initialExclusionTimestamp.Before(newExclusionTimestamp)).To(BeTrue())
				Expect(initialExclusionTimestamp).NotTo(Equal(newExclusionTimestamp))
			})
		})
	})

	When(
		"a process group should be removed and deletions are disabled and a new knob is rolled out",
		func() {
			var processGroupID fdbv1beta2.ProcessGroupID
			var initialCustomParameters fdbv1beta2.FoundationDBCustomParameters

			BeforeEach(func(ctx SpecContext) {
				availabilityCheck = false

				spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
				spec.AutomationOptions.RemovalMode = fdbv1beta2.PodUpdateModeNone
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

				storagePod := factory.RandomPickOnePod(fdbCluster.GetStoragePods(ctx).Items)
				log.Println("Selected Pod:", storagePod.Name, " to be replaced")
				fdbCluster.ReplacePod(ctx, storagePod, false)
				processGroupID = fixtures.GetProcessGroupID(storagePod)

				// Wait until the process group is marked for removal.
				Eventually(func(g Gomega) {
					processGroup := fdbv1beta2.FindProcessGroupByID(
						fdbCluster.GetCluster(ctx).Status.ProcessGroups,
						processGroupID,
					)

					out, err := json.Marshal(processGroup)
					g.Expect(err).NotTo(HaveOccurred())
					log.Println("waiting for marked to be removed", string(out))
					g.Expect(processGroup).NotTo(BeNil())
					g.Expect(processGroup.RemovalTimestamp).NotTo(BeNil())
				}).WithTimeout(10 * time.Minute).WithPolling(1 * time.Second).To(Succeed())

				initialCustomParameters = fdbCluster.GetCustomParameters(
					fdbv1beta2.ProcessClassStorage,
				)
				newCustomParameters := append(
					initialCustomParameters,
					"knob_max_trace_lines=1000000",
				)

				// Disable the operator bounce feature to ensure the targeted process group sees the changes.
				fdbCluster.SetKillProcesses(ctx, false, false)

				Expect(
					fdbCluster.SetCustomParameters(ctx,
						map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
							fdbv1beta2.ProcessClassStorage: newCustomParameters,
						},
						false,
					),
				).NotTo(HaveOccurred())

				// Wait until the process group has the incorrect command line
				Eventually(func(g Gomega) {
					processGroup := fdbv1beta2.FindProcessGroupByID(
						fdbCluster.GetCluster(ctx).Status.ProcessGroups,
						processGroupID,
					)

					out, err := json.Marshal(processGroup)
					g.Expect(err).NotTo(HaveOccurred())
					log.Println("Waiting for incorrect commandline", string(out))
					g.Expect(processGroup).NotTo(BeNil())
					g.Expect(processGroup.GetConditionTime(fdbv1beta2.IncorrectCommandLine)).
						NotTo(BeNil())
				}).WithTimeout(10 * time.Minute).WithPolling(1 * time.Second).To(Succeed())
			})

			AfterEach(func(ctx SpecContext) {
				spec := fdbCluster.GetCluster(ctx).Spec.DeepCopy()
				spec.AutomationOptions.RemovalMode = fdbv1beta2.PodUpdateModeZone
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)

				Expect(fdbCluster.SetCustomParameters(ctx,
					map[fdbv1beta2.ProcessClass]fdbv1beta2.FoundationDBCustomParameters{
						fdbv1beta2.ProcessClassStorage: initialCustomParameters,
					},
					false,
				)).NotTo(HaveOccurred())
			})

			It("should update the pod that is marked for removal", func(ctx SpecContext) {
				log.Println(
					"Make sure process group",
					processGroupID,
					"will be updated",
				)

				// Enable the kill feature again.
				fdbCluster.SetKillProcesses(ctx, true, false)
				// Make sure the process group is updated after some time.
				Eventually(func(g Gomega) {
					processGroup := fdbv1beta2.FindProcessGroupByID(
						fdbCluster.GetCluster(ctx).Status.ProcessGroups,
						processGroupID,
					)

					out, err := json.Marshal(processGroup)
					g.Expect(err).NotTo(HaveOccurred())
					log.Println("Waiting for process group to be updated", string(out))
					// Process group should still exist.
					g.Expect(processGroup).NotTo(BeNil())
					// Process group should be marked for removal.
					g.Expect(processGroup.RemovalTimestamp).NotTo(BeNil())
					// Process group should be updated with the new knobs.
					g.Expect(processGroup.GetConditionTime(fdbv1beta2.IncorrectCommandLine)).
						To(BeNil())
				}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
			})
		},
	)
})
