/*
 * operator_backup_test.go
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

package operatorbackup

/*
This test suite contains tests related to backup and restore with the operator.
*/

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/e2e/fixtures"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrlClient "sigs.k8s.io/controller-runtime/pkg/client"
)

var (
	factory     *fixtures.Factory
	fdbCluster  *fixtures.FdbCluster
	testOptions *fixtures.FactoryOptions
)

func init() {
	testOptions = fixtures.InitFlags()
}

var _ = BeforeSuite(func(ctx SpecContext) {
	factory = fixtures.CreateFactory(testOptions)

	badBackupVersion, err := fdbv1beta2.ParseFdbVersion("7.3.50")
	Expect(err).NotTo(HaveOccurred())
	goodBackupVersion, err := fdbv1beta2.ParseFdbVersion("7.3.62")
	Expect(err).NotTo(HaveOccurred())

	version := factory.GetFDBVersion()
	if version.IsAtLeast(badBackupVersion) && !version.IsAtLeast(goodBackupVersion) {
		Skip("version has a bug in the backup version that prevents tests to succeed")
	}

	if factory.GetFDBVersion().String() == "7.1.63" {
		Skip("Skip backup tests with 7.1.63 as this version has a bug in the fdbbackup agent")
	}

	// Create a blobstore for testing backups and restore.
	factory.CreateBlobstoreIfAbsent(ctx, factory.SingleNamespace(ctx))
})

var _ = AfterSuite(func(ctx SpecContext) {
	if CurrentSpecReport().Failed() {
		log.Printf("failed due to %s", CurrentSpecReport().FailureMessage())
	}
	factory.Shutdown(ctx)
})

var _ = Describe("Operator Backup", Label("e2e", "pr", "foundationdb-pr"), func() {
	When("a cluster has backups enabled and then restored", func() {
		var keyValues []fixtures.KeyValue
		var prefix byte = 'a'
		var backup *fixtures.FdbBackup
		var restore *fixtures.FdbRestore

		BeforeEach(func(ctx SpecContext) {
			fdbCluster = factory.CreateFdbCluster(ctx,
				fixtures.DefaultClusterConfig(false),
			)
		})

		// Delete the backup and restore resource after each test. And make sure that the data in the cluster is cleared.
		AfterEach(func(ctx SpecContext) {
			if backup != nil {
				backup.Destroy(ctx)
			}
			if restore != nil {
				restore.Destroy(ctx)
			}

			namespace := fdbCluster.Namespace()
			// Delete the FDB cluster to have a clean start.
			Expect(fdbCluster.DeleteWithWaitForTearDown(ctx, true)).To(Succeed())
			// Restart the operator pods.
			factory.RecreateOperatorPods(ctx, namespace)
		})

		// TODO (johscheuer): Create a test case with two different backups.

		When("the default backup system is used", func() {
			// shouldPauseBackup controls whether the backup is paused or stopped after reaching a restorable version.
			// Use pause when the test needs to resume the same backup (e.g. to run modify), since pause suspends
			// the backup agents while keeping the backup active. Use stop (the default) when the backup is complete
			// and a new backup would be acceptable, since stop terminates the backup via fdbbackup discontinue.
			var useRestorableVersion, skipRestore, shouldPauseBackup bool
			var backupConfiguration *fixtures.FdbBackupConfiguration
			var currentRestorableVersion *uint64

			BeforeEach(func(_ SpecContext) {
				skipRestore = false
				shouldPauseBackup = false
			})

			JustBeforeEach(func(ctx SpecContext) {
				log.Printf(
					"creating backup for cluster, skipRestore: %t, useRestorableVersion: %t, shouldPauseBackup: %t\n",
					skipRestore,
					useRestorableVersion,
					shouldPauseBackup,
				)
				var restorableVersion uint64
				keyValues = fdbCluster.GenerateRandomValues(10, prefix)

				switch ptr.Deref(
					backupConfiguration.BackupMode,
					fdbv1beta2.BackupModeContinuous,
				) {
				case fdbv1beta2.BackupModeContinuous:
					// For the continuous backup we want to start the backup first and then write some data.
					backup = factory.CreateBackupForCluster(ctx, fdbCluster, backupConfiguration)
					fdbCluster.WriteKeyValues(ctx, keyValues)
					if backup.GetBackup(ctx).GetBackupType() != fdbv1beta2.BackupTypeUnmanaged {
						restorableVersion = backup.WaitForRestorableVersion(
							ctx,
							fdbCluster.GetClusterVersion(ctx),
						)
						if shouldPauseBackup {
							backup.Pause(ctx)
						} else {
							backup.Stop(ctx)
						}
					}
				case fdbv1beta2.BackupModeOneTime:
					// In case of the one time backup we have to first write the keys and then do the backup.
					fdbCluster.WriteKeyValues(ctx, keyValues)
					currentVersion := fdbCluster.GetClusterVersion(ctx)
					backup = factory.CreateBackupForCluster(ctx, fdbCluster, backupConfiguration)
					if backup.GetBackup(ctx).GetBackupType() != fdbv1beta2.BackupTypeUnmanaged {
						restorableVersion = backup.WaitForRestorableVersion(
							ctx,
							currentVersion,
						)
					}
				}

				// Delete the data and restore it again.
				fdbCluster.ClearRange(ctx, []byte{prefix}, 60)
				if useRestorableVersion {
					currentRestorableVersion = ptr.To(restorableVersion)
				}
				if !skipRestore {
					restore = factory.CreateRestoreForCluster(ctx, backup, currentRestorableVersion)
				}
			})

			When("the backup should not be managed", func() {
				BeforeEach(func(_ SpecContext) {
					// The backup is not managed by the operator, so we can skip it.
					skipRestore = true
					backupConfiguration = &fixtures.FdbBackupConfiguration{
						BackupType: ptr.To(fdbv1beta2.BackupTypeUnmanaged),
					}
				})

				When("the backup was not started externally", func() {
					It(
						"should only have data for the backup deployment", func(ctx SpecContext) {
							currentBackup := backup.GetBackup(ctx)
							Expect(currentBackup.Status.DeploymentConfigured).Should(BeTrue())
							Expect(currentBackup.Status.BackupDetails.Running).Should(BeFalse())
							Expect(currentBackup.Status.BackupDetails.Restorable).Should(BeFalse())
						},
					)
				})
			})

			When("the continuous backup mode is used", func() {
				BeforeEach(func(_ SpecContext) {
					skipRestore = false
					backupConfiguration = &fixtures.FdbBackupConfiguration{
						BackupType: ptr.To(fdbv1beta2.BackupTypeDefault),
						BackupMode: ptr.To(fdbv1beta2.BackupModeContinuous),
					}
				})

				When("expiration is requested through the backup resource", func() {
					BeforeEach(func() {
						skipRestore = true
						shouldPauseBackup = true
					})

					DescribeTable(
						"preserves the requested checkpoint during expiration",
						func(ctx SpecContext, protectOlderCheckpoint bool) {
							status := backup.RunStatusCommand(ctx)
							Expect(status.LatestRestorablePoint).NotTo(BeNil())
							Expect(status.LatestRestorablePoint.Version).NotTo(BeNil())
							olderCheckpoint := *status.LatestRestorablePoint.Version
							snapshots := describeBackupSnapshots(ctx, backup)
							Expect(snapshots).NotTo(BeEmpty())
							oldSnapshot := snapshots[0]
							Expect(oldSnapshot.Restorable).To(BeTrue())
							Expect(oldSnapshot.End.EpochSeconds).To(BeNumerically(">", 0))
							cutoff := metav1.NewTime(
								time.Unix(oldSnapshot.End.EpochSeconds, 0).Add(time.Minute),
							)

							// Restore the test data cleared by setup before resuming the paused backup
							fdbCluster.WriteKeyValues(ctx, keyValues)
							backup.Start(ctx)
							backup.SetSnapshotInterval(ctx, 30)
							var retainedSnapshot backupSnapshot
							Eventually(func() bool {
								for _, candidate := range describeBackupSnapshots(ctx, backup) {
									if candidate.Restorable &&
										candidate.Start.EpochSeconds > cutoff.Add(time.Minute).
											Unix() {
										retainedSnapshot = candidate
										return true
									}
								}
								return false
							}).WithTimeout(10 * time.Minute).WithPolling(10 * time.Second).Should(BeTrue())
							backup.Stop(ctx)
							before := backup.RunDescribeCommand(ctx)
							Expect(before.TotalSnapshotBytes).NotTo(BeNil())
							Expect(*before.TotalSnapshotBytes).To(BeNumerically(">", 0))
							protectedVersion := retainedSnapshot.End.Version
							expectedPhase := fdbv1beta2.BackupExpirationPhaseSucceeded
							if protectOlderCheckpoint {
								protectedVersion = olderCheckpoint
								expectedPhase = fdbv1beta2.BackupExpirationPhaseFailed
							}
							spec := backup.GetBackup(ctx).Spec.DeepCopy()
							spec.Expiration = &fdbv1beta2.BackupExpiration{
								ExpireAfter: ptr.To(
									metav1.Duration{
										Duration: time.Since(cutoff.Time).Truncate(time.Second),
									},
								),
								RestorableAfterVersion: ptr.To(int64(protectedVersion)),
							}
							backup.UpdateBackupSpecWithSpec(spec)
							Eventually(func(g Gomega) {
								currentStatus := backup.GetBackup(ctx).Status.Expiration
								g.Expect(currentStatus).NotTo(BeNil())
								g.Expect(currentStatus.Phase).To(Equal(expectedPhase))
							}).WithTimeout(10 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
							after := backup.RunDescribeCommand(ctx)
							Expect(ptr.Deref(after.Restorable, false)).To(BeTrue())
							Expect(after.TotalSnapshotBytes).NotTo(BeNil())
							snapshots = describeBackupSnapshots(ctx, backup)
							if protectOlderCheckpoint {
								Expect(
									*after.TotalSnapshotBytes,
								).To(Equal(*before.TotalSnapshotBytes))
								Expect(
									snapshots,
								).To(ContainElement(HaveField("Start.Version", oldSnapshot.Start.Version)))
								expectExpirationRefused(ctx, factory, backup)
							} else {
								Expect(
									*after.TotalSnapshotBytes,
								).To(BeNumerically("<", *before.TotalSnapshotBytes))
								Expect(
									snapshots,
								).NotTo(ContainElement(HaveField("Start.Version", oldSnapshot.Start.Version)))
							}
							Expect(snapshots).To(ContainElement(And(
								HaveField("Start.Version", retainedSnapshot.Start.Version),
								HaveField("Restorable", true),
							)))
							// Restore the protected checkpoint to verify that expiration preserved the test data
							fdbCluster.ClearRange(ctx, []byte{prefix}, 60)
							restore = factory.CreateRestoreForCluster(
								ctx,
								backup,
								&protectedVersion,
							)
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).To(Equal(keyValues))
						},
						Entry("expires old data when the newer checkpoint is protected", false),
						Entry(
							"refuses expiration when an older checkpoint is protected despite a newer snapshot",
							true,
						),
					)
				})

				When("no restorable version is specified", func() {
					JustBeforeEach(func(ctx SpecContext) {
						// running describe command
						describeCommandOutput := backup.RunDescribeCommand(ctx)
						Expect(describeCommandOutput).NotTo(BeNil())
						if factory.GetFDBVersion().SupportsBackupEncryption() {
							Expect(describeCommandOutput.FileLevelEncryption).NotTo(BeNil())
							Expect(*describeCommandOutput.FileLevelEncryption).To(BeFalse())
						}

						Expect(describeCommandOutput.Restorable).NotTo(BeNil())
						Expect(*describeCommandOutput.Restorable).To(BeTrue())

						if factory.GetFDBVersion().UsesMutationLogType() {
							Expect(describeCommandOutput.MutationLogType).NotTo(BeNil())
							Expect(*describeCommandOutput.MutationLogType).To(Equal("default"))
							Expect(describeCommandOutput.Partitioned).To(BeNil())
						} else {
							Expect(describeCommandOutput.Partitioned).NotTo(BeNil())
							Expect(*describeCommandOutput.Partitioned).To(BeFalse())
							Expect(describeCommandOutput.MutationLogType).To(BeNil())
						}
					})

					It(
						"should restore the cluster successfully with a restorable version",
						func(ctx SpecContext) {
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).Should(Equal(keyValues))
						},
					)
				})

				// TODO (johscheuer): Enable once the CRD is updated.
				PWhen("a custom tag is used", func() {
					JustBeforeEach(func() {
						backupConfiguration.Tag = ptr.To(fdbv1beta2.BackupTag("testing"))
					})

					It(
						"should create the backup with the custom tag",
						func(ctx SpecContext) {
							Eventually(func(g Gomega) {
								status := backup.RunStatusCommand(ctx)
								g.Expect(status).ShouldNot(BeNil())
								g.Expect(status.Tag).ShouldNot(BeNil())
								g.Expect(status.Tag).
									Should(Equal(ptr.Deref(backupConfiguration.Tag, "")))
							})
						},
					)
				})

				When("encryption is enabled", func() {
					BeforeEach(func(_ SpecContext) {
						if !factory.GetFDBVersion().SupportsBackupEncryption() {
							Skip(
								"version doesn't support the encryption feature",
							)
						}

						backupConfiguration.EncryptionEnabled = true
					})

					AfterEach(func(ctx SpecContext) {
						if backup == nil {
							return
						}

						backup.Start(ctx)

						var statusBeforeAbort *fdbv1beta2.FoundationDBLiveBackupStatus
						Eventually(func(g Gomega) {
							statusBeforeAbort = backup.RunStatusCommand(ctx)
							g.Expect(statusBeforeAbort.Status.Running).To(BeTrue())
							g.Expect(statusBeforeAbort.Status.Name).
								To(Equal("RunningDifferentially"))
							g.Expect(statusBeforeAbort.UID).NotTo(BeNil())
							g.Expect(ptr.Deref(statusBeforeAbort.Restorable, false)).To(BeTrue())
							g.Expect(statusBeforeAbort.LatestRestorablePoint).NotTo(BeNil())
						}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())
						uidBeforeAbort := *statusBeforeAbort.UID

						backup.RunAbortCommand(ctx)

						Eventually(func(g Gomega) {
							statusAfterAbort := backup.RunStatusCommand(ctx)
							g.Expect(statusAfterAbort.Status.Running).To(BeFalse())
							g.Expect(statusAfterAbort.Status.Name).To(Equal("Aborted"))
							g.Expect(statusAfterAbort.UID).NotTo(BeNil())
							g.Expect(*statusAfterAbort.UID).To(Equal(uidBeforeAbort))
						}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())
					})

					When("running fdbbackup commands", func() {
						BeforeEach(func(_ SpecContext) {
							skipRestore = true
							shouldPauseBackup = true
						})

						JustBeforeEach(func(ctx SpecContext) {
							// running status command
							statusCommandOutput := backup.RunStatusCommand(ctx)
							Expect(statusCommandOutput).NotTo(BeNil())
							Expect(statusCommandOutput.SnapshotIntervalSeconds).To(Equal(864000))
							Expect(statusCommandOutput.UID).NotTo(BeNil())
							backupUID := *statusCommandOutput.UID

							// Running list command
							listCommandOutput := backup.RunListCommand(ctx)
							Expect(listCommandOutput).To(HaveLen(1))

							// running modify command to change the snapshot period
							// restart the backup before modifying since the backup is paused
							modifiedSnapshotPeriod := 900000
							backup.Start(ctx)
							backup.SetSnapshotInterval(ctx, modifiedSnapshotPeriod)
							// validating snapshot interval changed and the backup UID is same
							statusCommandOutput = backup.RunStatusCommand(ctx)
							Expect(statusCommandOutput).NotTo(BeNil())
							Expect(
								statusCommandOutput.SnapshotIntervalSeconds,
							).To(Equal(modifiedSnapshotPeriod))
							Expect(statusCommandOutput.UID).NotTo(BeNil())
							Expect(*statusCommandOutput.UID).To(Equal(backupUID))
							backup.Stop(ctx)

							// Running describe command
							describeCommandOutput := backup.RunDescribeCommand(ctx)
							Expect(describeCommandOutput.FileLevelEncryption).NotTo(BeNil())
							Expect(*describeCommandOutput.FileLevelEncryption).To(BeTrue())

							Expect(describeCommandOutput.Restorable).NotTo(BeNil())
							Expect(*describeCommandOutput.Restorable).To(BeTrue())

							if factory.GetFDBVersion().UsesMutationLogType() {
								Expect(describeCommandOutput.MutationLogType).NotTo(BeNil())
								Expect(*describeCommandOutput.MutationLogType).To(Equal("default"))
								Expect(describeCommandOutput.Partitioned).To(BeNil())
							} else {
								Expect(describeCommandOutput.Partitioned).NotTo(BeNil())
								Expect(*describeCommandOutput.Partitioned).To(BeFalse())
								Expect(describeCommandOutput.MutationLogType).To(BeNil())
							}
						})

						It(
							"should be able to restore the cluster successfully with a restorable version",
							func(ctx SpecContext) {
								restore = factory.CreateRestoreForCluster(
									ctx,
									backup,
									currentRestorableVersion,
								)
								Expect(
									fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
								).Should(Equal(keyValues))
							},
						)
					})

					When("running the expire command", func() {
						BeforeEach(func(_ SpecContext) {
							skipRestore = true
						})

						JustBeforeEach(func(ctx SpecContext) {
							describeBeforeExpire := backup.RunDescribeCommand(ctx)
							Expect(ptr.Deref(describeBeforeExpire.Restorable, false)).To(BeTrue())
							Expect(ptr.Deref(describeBeforeExpire.TotalSnapshotBytes, -1)).
								To(BeNumerically(">", int64(0)))
							// Expire all versions up to the maximum log end otherwise this test can be flaky, depending
							// on where the last log end actually falls.
							//
							// See https://github.com/apple/foundationdb/blob/release-7.4/fdbclient/BackupContainerFileSystem.actor.cpp#L954-L963
							//
							// The expire command will still print out that all data was expired for the specified version
							// even thought that it changes the end version silently.
							Expect(describeBeforeExpire.MaxLogEnd).NotTo(BeNil())
							Expect(describeBeforeExpire.MaxLogEnd.Version).NotTo(BeNil())
							expireVersion := ptr.Deref(describeBeforeExpire.MaxLogEnd.Version, 0)
							expireOutput := backup.RunExpireCommand(ctx, expireVersion)
							Expect(
								strings.TrimSpace(expireOutput),
							).To(HavePrefix("Final metadata update...\nAll data before version"))
						})

						It("should have deleted the backup snapshot data", func(ctx SpecContext) {
							Eventually(func(g Gomega) {
								describeAfterExpire := backup.RunDescribeCommand(ctx)
								g.Expect(ptr.Deref(describeAfterExpire.TotalSnapshotBytes, -1)).
									To(Equal(int64(0)))
								g.Expect(ptr.Deref(describeAfterExpire.Restorable, true)).
									To(BeFalse())
							}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())
						})
					})
				})

				// TODO (johscheuer): Enable test once the CRD in CI is updated.
				PWhen("using a restorable version", func() {
					BeforeEach(func(_ SpecContext) {
						useRestorableVersion = true
					})

					It(
						"should restore the cluster successfully with a restorable version",
						func(ctx SpecContext) {
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).Should(Equal(keyValues))
						},
					)
				})

				When("the replica count is changed", func() {
					JustBeforeEach(func(ctx SpecContext) {
						currentBackup := backup.GetBackup(ctx)
						backupSpec := currentBackup.Spec.DeepCopy()
						backupSpec.AgentCount = ptr.To(currentBackup.GetDesiredAgentCount() * 2)
						backup.UpdateBackupSpecWithSpec(backupSpec)
					})

					It("should update the running backup agent pods", func(ctx SpecContext) {
						desiredAgentCount := backup.GetBackup(ctx).GetDesiredAgentCount()
						Eventually(func() int {
							return len(backup.GetBackupPods(ctx).Items)
						}).WithTimeout(5 * time.Minute).WithPolling(5 * time.Second).Should(BeNumerically("==", desiredAgentCount))
					})
				})

				When("a pod is stuck in a terminal state", func() {
					terminalPodName := "terminal-pod"

					JustBeforeEach(func(ctx SpecContext) {
						currentBackup := backup.GetBackup(ctx)

						deployment := &appsv1.Deployment{}
						Expect(factory.GetControllerRuntimeClient().Get(ctx, ctrlClient.ObjectKey{
							Name:      internal.GetBackupDeploymentName(currentBackup),
							Namespace: currentBackup.Namespace,
						}, deployment)).To(Succeed())

						// Create a pod that is assigned to a node that doesn't exist.
						spec := deployment.Spec.Template.Spec
						spec.NodeName = "doesnotexist"
						terminalPod := &corev1.Pod{
							ObjectMeta: metav1.ObjectMeta{
								Name:      terminalPodName,
								Namespace: currentBackup.Namespace,
								Labels:    deployment.Spec.Template.Labels,
							},
							Spec: spec,
						}

						Expect(factory.GetControllerRuntimeClient().DeleteAllOf(ctx, &corev1.Pod{},
							ctrlClient.InNamespace(currentBackup.Namespace),
							ctrlClient.MatchingLabels(map[string]string{fdbv1beta2.BackupDeploymentPodLabel: currentBackup.Name + "-backup-agents"}),
						),
						).To(Succeed())

						Expect(
							factory.GetControllerRuntimeClient().Create(ctx, terminalPod),
						).To(Succeed())

						for _, backupAgentPod := range backup.GetBackupPods(ctx).Items {
							if backupAgentPod.Name == terminalPodName {
								continue
							}

							if !backupAgentPod.DeletionTimestamp.IsZero() {
								continue
							}

							Expect(
								factory.GetControllerRuntimeClient().
									Delete(ctx, ptr.To(backupAgentPod)),
							).To(Succeed())
						}
					})

					It("should delete the pod in terminal state", func(ctx SpecContext) {
						backup.ForceReconcile(ctx)
						Eventually(func(g Gomega) {
							for _, backupAgentPod := range backup.GetBackupPods(ctx).Items {
								log.Println(
									backupAgentPod.Name,
									"state:",
									backupAgentPod.Status.Phase,
								)
								g.Expect(backupAgentPod.Name).NotTo(Equal(terminalPodName))
							}
						}).WithTimeout(5 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
					})
				})
			})

			When("the one time backup mode is used", func() {
				BeforeEach(func(_ SpecContext) {
					skipRestore = false
					backupConfiguration = &fixtures.FdbBackupConfiguration{
						BackupType: ptr.To(fdbv1beta2.BackupTypeDefault),
						BackupMode: ptr.To(fdbv1beta2.BackupModeOneTime),
					}
				})

				When("no restorable version is specified", func() {
					It(
						"should restore the cluster successfully with a restorable version",
						func(ctx SpecContext) {
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).Should(Equal(keyValues))
						},
					)
				})

				When("encryption is enabled", func() {
					BeforeEach(func(_ SpecContext) {
						if !factory.GetFDBVersion().SupportsBackupEncryption() {
							Skip(
								"version doesn't support the encryption feature",
							)
						}

						backupConfiguration.EncryptionEnabled = true
					})

					It(
						"should restore the cluster successfully with a restorable version",
						func(ctx SpecContext) {
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).Should(Equal(keyValues))
						},
					)
				})

				// TODO (johscheuer): Enable test once the CRD in CI is updated.
				PWhen("using a restorable version", func() {
					BeforeEach(func(_ SpecContext) {
						useRestorableVersion = true
					})

					It(
						"should restore the cluster successfully with a restorable version",
						func(ctx SpecContext) {
							Expect(
								fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60),
							).Should(Equal(keyValues))
						},
					)
				})
			})
		})

		When("the partitioned backup system is used", func() {
			BeforeEach(func(ctx SpecContext) {
				// Versions before 7.4 have a few issues and will not work properly with the experimental feature.
				requiredFdbVersion, err := fdbv1beta2.ParseFdbVersion("7.4.5")
				Expect(err).NotTo(HaveOccurred())

				version := factory.GetFDBVersion()
				if !version.IsAtLeast(requiredFdbVersion) {
					Skip("version has a bug in the backup version that prevents tests to succeed")
				}
				log.Println("creating backup for cluster with partitioned log system")
				// Add additional backup workers to the cluster. Those will be used by the partitioned backup system.
				// The backup worker(not to be confused with the backup agent) will be used to back up the lof mutations.
				// We still need the backup agents to back up the key ranges.
				cluster := fdbCluster.GetCluster(ctx)
				spec := cluster.Spec.DeepCopy()
				processCounts, err := cluster.GetProcessCountsWithDefaults()
				Expect(err).NotTo(HaveOccurred())
				// We should create the same count of backup worker as we create log processes.
				spec.ProcessCounts.BackupWorker = processCounts.Log

				// We take the spec from the general process class as the starting point.
				generalProcessSpec := spec.Processes[fdbv1beta2.ProcessClassGeneral]
				processSpec := generalProcessSpec.DeepCopy()

				processSpec.PodTemplate.Spec.Volumes = append(
					processSpec.PodTemplate.Spec.Volumes,
					corev1.Volume{
						Name: "backup-credentials",
						VolumeSource: corev1.VolumeSource{
							Secret: &corev1.SecretVolumeSource{
								SecretName: factory.GetBackupSecretName(),
							},
						},
					},
				)

				for idx, container := range processSpec.PodTemplate.Spec.Containers {
					if container.Name != fdbv1beta2.MainContainerName {
						continue
					}

					// Make sure we add the FDB_BLOB_CREDENTIALS to ensure the backup worker has access to the
					// blob store.
					container.Env = append(container.Env, corev1.EnvVar{
						Name:  "FDB_BLOB_CREDENTIALS",
						Value: "/tmp/backup-credentials/credentials",
					})

					container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{
						Name:      "backup-credentials",
						ReadOnly:  true,
						MountPath: "/tmp/backup-credentials",
					})

					processSpec.PodTemplate.Spec.Containers[idx] = container
					break
				}
				spec.Processes[fdbv1beta2.ProcessClassBackup] = *processSpec
				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(fdbCluster.WaitForReconciliation(ctx)).To(Succeed())

				backup = factory.CreateBackupForCluster(ctx,
					fdbCluster,
					&fixtures.FdbBackupConfiguration{
						BackupType: ptr.To(fdbv1beta2.BackupTypePartitionedLog),
					},
				)
				keyValues = fdbCluster.GenerateRandomValues(10, prefix)
				fdbCluster.WriteKeyValues(ctx, keyValues)
				backup.WaitForRestorableVersion(ctx, fdbCluster.GetClusterVersion(ctx))
				backup.Stop(ctx)
			})

			It("should restore the cluster successfully", func(ctx SpecContext) {
				fdbCluster.ClearRange(ctx, []byte{prefix}, 60)
				factory.CreateRestoreForCluster(ctx, backup, nil)
				Expect(fdbCluster.GetRange(ctx, []byte{prefix}, 25, 60)).Should(Equal(keyValues))
			})

			AfterEach(func(ctx SpecContext) {
				// We have to make sure that the backup is deleted before proceeding.
				backup.Destroy(ctx)
				// Remove additional backup workers from the cluster.
				cluster := fdbCluster.GetCluster(ctx)
				spec := cluster.Spec.DeepCopy()
				spec.ProcessCounts.BackupWorker = -1
				delete(spec.Processes, fdbv1beta2.ProcessClassBackup)

				fdbCluster.UpdateClusterSpecWithSpec(ctx, spec)
				Expect(fdbCluster.WaitForReconciliation(ctx)).To(Succeed())
			})
		})
	})
})

type backupSnapshotVersion struct {
	Version      uint64
	EpochSeconds int64
}

type backupSnapshot struct {
	Start      backupSnapshotVersion
	End        backupSnapshotVersion
	Restorable bool
}

func describeBackupSnapshots(ctx SpecContext, backup *fixtures.FdbBackup) []backupSnapshot {
	GinkgoHelper()
	var description struct{ Snapshots []backupSnapshot }
	url, err := backup.GetBackup(ctx).BackupURL()
	Expect(err).NotTo(HaveOccurred())
	output := backup.RunCommandOnBackupPod(
		ctx,
		fmt.Sprintf("fdbbackup describe -d %q --json --version-timestamps", url),
	)
	Expect(json.Unmarshal([]byte(output), &description)).To(Succeed())
	return description.Snapshots
}

func expectExpirationRefused(
	ctx SpecContext,
	factory *fixtures.Factory,
	backup *fixtures.FdbBackup,
) {
	GinkgoHelper()
	currentBackup := backup.GetBackup(ctx)
	pods := &corev1.PodList{}
	Expect(factory.GetControllerRuntimeClient().List(ctx, pods,
		ctrlClient.InNamespace(currentBackup.Namespace),
		ctrlClient.MatchingLabels{"job-name": currentBackup.Status.Expiration.JobName},
	)).To(Succeed())
	Expect(pods.Items).NotTo(BeEmpty())
	for idx := range pods.Items {
		Expect(factory.GetLogsForPod(ctx, &pods.Items[idx], fdbv1beta2.MainContainerName, nil)).To(
			ContainSubstring(
				"Requested expiration would be unsafe.  Backup would not meet minimum restorability.",
			),
		)
	}
}
