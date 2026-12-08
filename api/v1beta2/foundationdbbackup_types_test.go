/*
 * foundationdbbackup_types_test.go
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

package v1beta2

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("[api] FoundationDBBackup", func() {
	var backup *FoundationDBBackup

	BeforeEach(func() {
		backup = &FoundationDBBackup{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sample-cluster",
				Namespace: "default",
			},
			Spec: FoundationDBBackupSpec{},
		}
	})

	When("checking reconciliation for backup", func() {
		It("should reconcile successfully", func() {
			var agentCount = 3

			createBackup := func() *FoundationDBBackup {
				return &FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name:       "sample-cluster",
						Namespace:  "default",
						Generation: 2,
					},
					Spec: FoundationDBBackupSpec{
						AgentCount: &agentCount,
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "test@test-service",
						},
					},
					Status: FoundationDBBackupStatus{
						Generations: BackupGenerationStatus{
							Reconciled: 1,
						},
						AgentCount:           3,
						DeploymentConfigured: true,
						BackupDetails: &FoundationDBBackupStatusBackupDetails{
							URL:                   "blobstore://test@test-service:443/sample-cluster?bucket=fdb-backups",
							Running:               true,
							SnapshotPeriodSeconds: 864000,
						},
					},
				}
			}

			backup = createBackup()
			result, err := backup.CheckReconciliation()
			Expect(result).To(BeTrue())
			Expect(err).NotTo(HaveOccurred())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled: 2,
			}))

			backup = createBackup()
			backup.Status.AgentCount = 5
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:             1,
				NeedsBackupAgentUpdate: 2,
			}))

			backup = createBackup()
			agentCount = 0
			backup.Status.AgentCount = 0
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeTrue())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled: 2,
			}))

			backup = createBackup()
			agentCount = 3
			backup.Status.BackupDetails = nil
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:       1,
				NeedsBackupStart: 2,
			}))

			backup = createBackup()
			backup.Spec.BackupState = BackupStateStopped
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:      1,
				NeedsBackupStop: 2,
			}))

			backup = createBackup()
			backup.Status.BackupDetails = nil
			backup.Spec.BackupState = BackupStateStopped
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeTrue())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled: 2,
			}))

			backup = createBackup()
			backup.Status.BackupDetails.Running = false
			backup.Spec.BackupState = BackupStateStopped
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeTrue())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled: 2,
			}))

			backup = createBackup()
			backup.Spec.BackupState = BackupStatePaused
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:             1,
				NeedsBackupPauseToggle: 2,
			}))

			backup = createBackup()
			backup.Spec.BackupState = BackupStatePaused
			backup.Status.BackupDetails = nil
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:             1,
				NeedsBackupStart:       2,
				NeedsBackupPauseToggle: 2,
			}))

			backup = createBackup()
			backup.Spec.BackupState = BackupStatePaused
			backup.Status.BackupDetails.Paused = true
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeTrue())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled: 2,
			}))

			backup = createBackup()
			backup.Status.BackupDetails.Paused = true
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:             1,
				NeedsBackupPauseToggle: 2,
			}))

			backup = createBackup()
			backup.Spec.SnapshotPeriodSeconds = new(100000)
			result, err = backup.CheckReconciliation()
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeFalse())
			Expect(backup.Status.Generations).To(Equal(BackupGenerationStatus{
				Reconciled:                 1,
				NeedsBackupReconfiguration: 2,
			}))
			backup.Spec.SnapshotPeriodSeconds = nil
		})
	})

	When("checking if a backup needs reconfiguration", func() {
		var runningBackup *FoundationDBBackup

		BeforeEach(func() {
			runningBackup = &FoundationDBBackup{
				ObjectMeta: metav1.ObjectMeta{Name: "sample-cluster", Namespace: "default"},
				Spec: FoundationDBBackupSpec{
					BlobStoreConfiguration: &BlobStoreConfiguration{
						AccountName: "test@test-service",
					},
				},
				Status: FoundationDBBackupStatus{
					BackupDetails: &FoundationDBBackupStatusBackupDetails{
						URL:                   "blobstore://test@test-service:443/sample-cluster?bucket=fdb-backups",
						Running:               true,
						SnapshotPeriodSeconds: 864000,
					},
				},
			}
		})

		It("should not need reconfiguration if nothing changed", func() {
			Expect(runningBackup.NeedsBackupReconfiguration()).To(BeFalse())
		})

		It(
			"should need reconfiguration for a continuous backup with a different snapshot period",
			func() {
				runningBackup.Status.BackupDetails.SnapshotPeriodSeconds = 0
				Expect(runningBackup.NeedsBackupReconfiguration()).To(BeTrue())
			},
		)

		It(
			"should not need reconfiguration for a one-time backup, as modify is only supported for continuous backups",
			func() {
				runningBackup.Spec.BackupMode = new(BackupModeOneTime)
				runningBackup.Status.BackupDetails.SnapshotPeriodSeconds = 0
				runningBackup.Status.BackupDetails.URL = "blobstore://other@test-service:443/other?bucket=fdb-backups"
				Expect(runningBackup.NeedsBackupReconfiguration()).To(BeFalse())
			},
		)
	})

	When("the blob store configuration is missing or invalid", func() {
		It("should not panic when getting the bucket and backup name", func() {
			Expect(backup.Bucket()).To(Equal("fdb-backups"))
			Expect(backup.BackupName()).To(Equal("sample-cluster"))
		})

		It("should return an error when getting the backup URL", func() {
			_, err := backup.BackupURL()
			Expect(err).To(HaveOccurred())
			_, err = backup.BaseURL()
			Expect(err).To(HaveOccurred())
		})

		It("should not need reconfiguration and not panic", func() {
			backup.Status.BackupDetails = &FoundationDBBackupStatusBackupDetails{Running: true}
			Expect(backup.NeedsBackupReconfiguration()).To(BeFalse())
		})

		It(
			"should fail validation for a managed backup without a blob store configuration",
			func() {
				Expect(
					backup.Validate(nil),
				).To(MatchError(ContainSubstring("blobStoreConfiguration")))
			},
		)

		It(
			"should pass validation for an unmanaged backup without a blob store configuration",
			func() {
				backup.Spec.BackupType = new(BackupTypeUnmanaged)
				Expect(backup.Validate(nil)).To(Succeed())
			},
		)

		It("should reject a bucket in the URL parameters", func() {
			backup.Spec.BlobStoreConfiguration = &BlobStoreConfiguration{
				AccountName:   "test@test-service",
				URLParameters: []URLParameter{"bucket=other"},
			}
			Expect(backup.Validate(nil)).To(MatchError(ContainSubstring("bucket")))
			_, err := backup.BackupURL()
			Expect(err).To(MatchError(ContainSubstring("bucket")))
		})
	})

	When("checking the backup state", func() {
		It("should show the correct state", func() {
			Expect(backup.ShouldRun()).To(BeTrue())
			Expect(backup.ShouldBePaused()).To(BeFalse())

			backup.Spec.BackupState = BackupStateRunning
			Expect(backup.ShouldRun()).To(BeTrue())
			Expect(backup.ShouldBePaused()).To(BeFalse())

			backup.Spec.BackupState = BackupStateStopped
			Expect(backup.ShouldRun()).To(BeFalse())
			Expect(backup.ShouldBePaused()).To(BeFalse())

			backup.Spec.BackupState = BackupStatePaused
			Expect(backup.ShouldRun()).To(BeTrue())
			Expect(backup.ShouldBePaused()).To(BeTrue())
		})
	})

	When("getting the snapshot time", func() {
		It("should return the snapshot time", func() {
			Expect(backup.SnapshotPeriodSeconds()).To(Equal(864000))

			period := 60
			backup.Spec.SnapshotPeriodSeconds = &period
			Expect(backup.SnapshotPeriodSeconds()).To(Equal(60))
		})
	})

	When("getting the backup URL", func() {
		DescribeTable(
			"should generate the correct backup URL",
			func(backup FoundationDBBackup, expected string) {
				backupURL, err := backup.BackupURL()
				Expect(backupURL).To(Equal(expected))
				Expect(err).NotTo(HaveOccurred())
			},
			Entry("A Backup with a blobstore config with backup name",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							BackupName:  "test",
						},
					},
				},
				"blobstore://account@account:443/test?bucket=fdb-backups"),
			Entry(
				"A Backup with a blobstore config with backup name without user and password information",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "@account",
							BackupName:  "test",
						},
					},
				},
				"blobstore://@account:443/test?bucket=fdb-backups",
			),
			Entry("A Backup with a blobstore config with a bucket name",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							Bucket:      "my-bucket",
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=my-bucket"),
			Entry("A Backup with a blobstore config with a bucket and backup name",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							BackupName:  "test",
							Bucket:      "my-bucket",
						},
					},
				},
				"blobstore://account@account:443/test?bucket=my-bucket"),
			Entry(
				"A Backup with a blobstore config with a bucket and backup name and a defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account:931",
							BackupName:  "test",
							Bucket:      "my-bucket",
						},
					},
				},
				"blobstore://account@account:931/test?bucket=my-bucket",
			),
			Entry(
				"A Backup with a blobstore config with a bucket and backup name and HTTPS parameters",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							BackupName:  "test",
							Bucket:      "my-bucket",
							URLParameters: []URLParameter{
								"secure_connection=1",
							},
						},
					},
				},
				"blobstore://account@account:443/test?bucket=my-bucket&secure_connection=1",
			),
			Entry(
				"A Backup with a blobstore config with a bucket and backup name and HTTPS parameters (shorthand)",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							BackupName:  "test",
							Bucket:      "my-bucket",
							URLParameters: []URLParameter{
								"sc=1",
							},
						},
					},
				},
				"blobstore://account@account:443/test?bucket=my-bucket&sc=1",
			),
			Entry(
				"A Backup with a blobstore config with HTTP parameters and backup and bucket name",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							BackupName:  "test",
							Bucket:      "my-bucket",
							URLParameters: []URLParameter{
								"secure_connection=0",
							},
						},
					},
				},
				"blobstore://account@account:80/test?bucket=my-bucket&secure_connection=0",
			),
			Entry("A Backup with a blobstore config with HTTP parameters",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"secure_connection=0",
							},
						},
					},
				},
				"blobstore://account@account:80/mybackup?bucket=fdb-backups&secure_connection=0"),
			Entry("A Backup with a blobstore config with HTTP parameters and a defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account:8453",
							URLParameters: []URLParameter{
								"secure_connection=0",
							},
						},
					},
				},
				"blobstore://account@account:8453/mybackup?bucket=fdb-backups&secure_connection=0"),
			Entry(
				"A Backup with a blobstore config with HTTP parameters (shorthand) and a defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account:8453",
							URLParameters: []URLParameter{
								"sc=0",
							},
						},
					},
				},
				"blobstore://account@account:8453/mybackup?bucket=fdb-backups&sc=0",
			),
			Entry("A Backup with a blobstore config with invalid HTTP parameters",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"secure_con=0",
							},
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=fdb-backups&secure_con=0"),
			Entry(
				"A Backup with a blobstore config with invalid HTTP parameters and a defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account:633",
							URLParameters: []URLParameter{
								"secure_con=0",
							},
						},
					},
				},
				"blobstore://account@account:633/mybackup?bucket=fdb-backups&secure_con=0",
			),
			Entry(
				"A Backup with a blobstore config with IPv6 and a defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]:633",
						},
					},
				},
				"blobstore://account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]:633/mybackup?bucket=fdb-backups",
			),
			Entry(
				"A Backup with a blobstore config with IPv6 and no defined port",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]",
						},
					},
				},
				"blobstore://account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]:443/mybackup?bucket=fdb-backups",
			),
			Entry(
				"A Backup with a blobstore config with a custom header parameter",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"secure_connection=1",
								"header=x-amz-storage-class:STANDARD_IA",
							},
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=fdb-backups&header=x-amz-storage-class:STANDARD_IA&secure_connection=1",
			),
			Entry(
				"A Backup with a blobstore config with multiple header parameters",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"header=x-b:2",
								"secure_connection=1",
								"header=x-a:1",
								"header=x-b:3",
							},
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=fdb-backups&header=x-b:2&header=x-a:1&header=x-b:3&secure_connection=1",
			),
			Entry(
				"A Backup with a blobstore config with a repeated non-header parameter uses the last value",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"region=a",
								"region=b",
							},
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=fdb-backups&region=b",
			),
			Entry(
				"A Backup with a blobstore config with a parameter value containing an equals sign",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@account",
							URLParameters: []URLParameter{
								"header=x-custom:abc==",
							},
						},
					},
				},
				"blobstore://account@account:443/mybackup?bucket=fdb-backups&header=x-custom:abc==",
			),
			Entry(
				"A Backup with a blobstore config with IPv6 and no defined port (sc=0)",
				FoundationDBBackup{
					ObjectMeta: metav1.ObjectMeta{
						Name: "mybackup",
					},
					Spec: FoundationDBBackupSpec{
						BlobStoreConfiguration: &BlobStoreConfiguration{
							AccountName: "account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]",
							URLParameters: []URLParameter{
								"sc=0",
							},
						},
					},
				},
				"blobstore://account@[2001:0db8:85a3:0000:0000:8a2e:0370:7334]:80/mybackup?bucket=fdb-backups&sc=0",
			),
		)
	})

	When("checking for duplicate URL parameters", func() {
		It("should report keys that are set more than once", func() {
			config := &BlobStoreConfiguration{
				URLParameters: []URLParameter{
					"secure_connection=1",
					"header=a:b",
					"header=c:d",
					"region=a",
					"region=b",
					"invalid",
				},
			}
			// header can be repeated, FDB merges all values.
			Expect(duplicatedParams(config)).To(Equal([]string{"region"}))
		})

		It("should return nothing without duplicates", func() {
			config := &BlobStoreConfiguration{
				URLParameters: []URLParameter{"secure_connection=1", "header=a:b"},
			}
			Expect(duplicatedParams(config)).To(BeEmpty())
		})
	})

	When("testing backup mode functionality", func() {
		Context("GetBackupMode method", func() {
			It("should return continuous as default when BackupMode is nil", func() {
				backup.Spec.BackupMode = nil
				Expect(backup.GetBackupMode()).To(Equal(BackupModeContinuous))
			})

			It("should return continuous when explicitly set", func() {
				mode := BackupModeContinuous
				backup.Spec.BackupMode = &mode
				Expect(backup.GetBackupMode()).To(Equal(BackupModeContinuous))
			})

			It("should return one-time when explicitly set", func() {
				mode := BackupModeOneTime
				backup.Spec.BackupMode = &mode
				Expect(backup.GetBackupMode()).To(Equal(BackupModeOneTime))
			})
		})

		Context("ShouldRun method for different backup modes", func() {
			It("should run continuous backup by default", func() {
				backup.Spec.BackupState = BackupStateRunning
				Expect(backup.ShouldRun()).To(BeTrue())
			})

			It("should not run completed one-time backup", func() {
				mode := BackupModeOneTime
				backup.Spec.BackupMode = &mode
				backup.Spec.BackupState = BackupStateRunning
				backup.Status.BackupDetails = &FoundationDBBackupStatusBackupDetails{
					Restorable: true,
				}
				Expect(backup.ShouldRun()).To(BeFalse())
			})

			It("should run uncompleted one-time backup", func() {
				mode := BackupModeOneTime
				backup.Spec.BackupMode = &mode
				backup.Spec.BackupState = BackupStateRunning
				backup.Status.BackupDetails = &FoundationDBBackupStatusBackupDetails{
					Restorable: false,
				}
				Expect(backup.ShouldRun()).To(BeTrue())
			})
		})
	})
})

func duplicatedParams(config *BlobStoreConfiguration) []string {
	duplicated, _ := config.InvalidURLParameters()

	return duplicated
}
