/*
 * foundationdbcluster_types_test.go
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
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
)

var _ = Describe("[api] FoundationDBCluster", func() {
	log := logf.Log.WithName("controller")

	When("getting the default role counts", func() {
		When("the version does not supports grv and commit proxies", func() {
			It("should return the default role counts", func() {
				cluster := &FoundationDBCluster{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "foo",
						Namespace: "default",
					},
					Spec: FoundationDBClusterSpec{
						DatabaseConfiguration: DatabaseConfiguration{
							RedundancyMode: RedundancyModeDouble,
						},
						Version: "6.3.24",
					},
				}

				counts := cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:    3,
					Logs:       3,
					Proxies:    3,
					Resolvers:  1,
					RemoteLogs: -1,
					LogRouters: -1,
				}))
				Expect(counts.Map()).To(Equal(map[ProcessClass]int{
					"logs":           3,
					"proxies":        3,
					"resolvers":      1,
					"commit_proxies": 0,
					"grv_proxies":    0,
					"remote_logs":    -1,
					"log_routers":    -1,
				}))
				Expect(cluster.Spec.DatabaseConfiguration.RoleCounts).To(Equal(RoleCounts{}))

				cluster.Spec.DatabaseConfiguration.UsableRegions = 2
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:    3,
					Logs:       3,
					Proxies:    3,
					Resolvers:  1,
					RemoteLogs: 3,
					LogRouters: 3,
				}))
				Expect(counts.Map()).To(Equal(map[ProcessClass]int{
					"logs":           3,
					"proxies":        3,
					"commit_proxies": 0,
					"grv_proxies":    0,
					"resolvers":      1,
					"remote_logs":    3,
					"log_routers":    3,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Storage: 5,
				}

				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:    5,
					Logs:       3,
					Proxies:    3,
					Resolvers:  1,
					RemoteLogs: 3,
					LogRouters: 3,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Logs: 8,
				}
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:    3,
					Logs:       8,
					Proxies:    3,
					Resolvers:  1,
					RemoteLogs: 8,
					LogRouters: 8,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Logs:       4,
					RemoteLogs: 5,
					LogRouters: 6,
				}
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:    3,
					Logs:       4,
					Proxies:    3,
					Resolvers:  1,
					RemoteLogs: 5,
					LogRouters: 6,
				}))
			})
		})

		When("the version supports grv and commit proxies", func() {
			var cluster *FoundationDBCluster

			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "foo",
						Namespace: "default",
					},
					Spec: FoundationDBClusterSpec{
						DatabaseConfiguration: DatabaseConfiguration{
							RedundancyMode: RedundancyModeDouble,
						},
						Version: "7.0.0",
					},
				}
			})

			It("should return the default role counts", func() {
				counts := cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          3,
					Proxies:       3,
					CommitProxies: 0,
					GrvProxies:    0,
					Resolvers:     1,
					RemoteLogs:    -1,
					LogRouters:    -1,
				}))
				Expect(counts.Map()).To(Equal(map[ProcessClass]int{
					"logs":           3,
					"proxies":        3,
					"resolvers":      1,
					"remote_logs":    -1,
					"log_routers":    -1,
					"commit_proxies": 0,
					"grv_proxies":    0,
				}))
				Expect(cluster.Spec.DatabaseConfiguration.RoleCounts).To(Equal(RoleCounts{}))

				cluster.Spec.DatabaseConfiguration.UsableRegions = 2
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          3,
					CommitProxies: 0,
					GrvProxies:    0,
					Proxies:       3,
					Resolvers:     1,
					RemoteLogs:    3,
					LogRouters:    3,
				}))
				Expect(counts.Map()).To(Equal(map[ProcessClass]int{
					"logs":           3,
					"proxies":        3,
					"resolvers":      1,
					"remote_logs":    3,
					"log_routers":    3,
					"commit_proxies": 0,
					"grv_proxies":    0,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Storage: 5,
				}

				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:       5,
					Logs:          3,
					Proxies:       3,
					GrvProxies:    0,
					CommitProxies: 0,
					Resolvers:     1,
					RemoteLogs:    3,
					LogRouters:    3,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Logs: 8,
				}
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          8,
					CommitProxies: 0,
					GrvProxies:    0,
					Proxies:       3,
					Resolvers:     1,
					RemoteLogs:    8,
					LogRouters:    8,
				}))

				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Logs:       4,
					RemoteLogs: 5,
					LogRouters: 6,
				}
				counts = cluster.GetRoleCountsWithDefaults()
				Expect(counts).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          4,
					Proxies:       3,
					GrvProxies:    0,
					CommitProxies: 0,
					Resolvers:     1,
					RemoteLogs:    5,
					LogRouters:    6,
				}))

			})

			It("should return the correct counts when all proxies are unconfigured", func() {
				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Proxies:       0,
					CommitProxies: 0,
					GrvProxies:    0,
				}
				Expect(cluster.GetRoleCountsWithDefaults()).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          3,
					Proxies:       3,
					GrvProxies:    0,
					CommitProxies: 0,
					Resolvers:     1,
					RemoteLogs:    -1,
					LogRouters:    -1,
				}))
			})

			It("should return the correct counts when only proxies are configured", func() {
				cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
					Proxies:       3,
					CommitProxies: 0,
					GrvProxies:    0,
				}
				Expect(cluster.GetRoleCountsWithDefaults()).To(Equal(RoleCounts{
					Storage:       3,
					Logs:          3,
					Proxies:       3,
					GrvProxies:    0,
					CommitProxies: 0,
					Resolvers:     1,
					RemoteLogs:    -1,
					LogRouters:    -1,
				}))
			})

			It(
				"should return the correct counts when only proxies are unconfigured and grv_proxies/commit_proxies are configured",
				func() {
					cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
						Proxies:       0,
						CommitProxies: 9,
						GrvProxies:    4,
					}
					Expect(cluster.GetRoleCountsWithDefaults()).To(Equal(RoleCounts{
						Storage:       3,
						Logs:          3,
						Proxies:       0,
						GrvProxies:    4,
						CommitProxies: 9,
						Resolvers:     1,
						RemoteLogs:    -1,
						LogRouters:    -1,
					}))
				},
			)

			It(
				"should return the correct counts when proxies, grv_proxies are unconfigured and commit_proxies configured",
				func() {
					cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
						Proxies:       0,
						CommitProxies: 3,
						GrvProxies:    0,
					}
					Expect(cluster.GetRoleCountsWithDefaults()).To(Equal(RoleCounts{
						Storage:       3,
						Logs:          3,
						Proxies:       0,
						GrvProxies:    1,
						CommitProxies: 3,
						Resolvers:     1,
						RemoteLogs:    -1,
						LogRouters:    -1,
					}))
				},
			)

			It(
				"should return the correct counts when proxies, commit_proxies are unconfigured and grv_proxies configured",
				func() {
					cluster.Spec.DatabaseConfiguration.RoleCounts = RoleCounts{
						Proxies:       0,
						CommitProxies: 0,
						GrvProxies:    5,
					}
					Expect(cluster.GetRoleCountsWithDefaults()).To(Equal(RoleCounts{
						Storage:       3,
						Logs:          3,
						Proxies:       0,
						GrvProxies:    5,
						CommitProxies: 2,
						Resolvers:     1,
						RemoteLogs:    -1,
						LogRouters:    -1,
					}))
				},
			)

		})
	})

	When("getting the default process counts", func() {
		var cluster *FoundationDBCluster
		BeforeEach(func() {
			cluster = &FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "foo",
					Namespace: "default",
				},
				Spec: FoundationDBClusterSpec{
					Version: Versions.Default.String(),
					DatabaseConfiguration: DatabaseConfiguration{
						RedundancyMode: RedundancyModeDouble,
						RoleCounts: RoleCounts{
							Storage:       5,
							Logs:          3,
							Proxies:       3,
							GrvProxies:    4,
							CommitProxies: 12,
							Resolvers:     1,
						},
					},
				},
			}
		})

		It("should return the default process counts", func() {
			counts, err := cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       4,
				Stateless: 22,
			}))
			Expect(counts.Map()).To(Equal(map[ProcessClass]int{
				ProcessClassStorage:   5,
				ProcessClassLog:       4,
				ProcessClassStateless: 22,
			}))
			Expect(cluster.Spec.ProcessCounts).To(Equal(ProcessCounts{}))

			cluster.Spec.ProcessCounts = ProcessCounts{
				Storage: 10,
			}
			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts.Storage).To(Equal(10))

			cluster.Spec.ProcessCounts = ProcessCounts{
				ClusterController: 3,
			}
			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts.Stateless).To(Equal(21))
			Expect(counts.ClusterController).To(Equal(3))
			Expect(counts.Map()).To(Equal(map[ProcessClass]int{
				ProcessClassStorage:           5,
				ProcessClassLog:               4,
				ProcessClassStateless:         21,
				ProcessClassClusterController: 3,
			}))

			cluster.Spec.ProcessCounts = ProcessCounts{
				Log: 2,
			}
			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts.Log).To(Equal(2))

			cluster.Spec.ProcessCounts = ProcessCounts{}
			cluster.Spec.DatabaseConfiguration.RemoteLogs = 4
			cluster.Spec.DatabaseConfiguration.LogRouters = 8

			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       5,
				Stateless: 22,
			}))
		})
	})

	When("getting the default process counts with cross cluster replication", func() {
		It("should return the default process counts", func() {
			cluster := &FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "foo",
					Namespace: "default",
				},
				Spec: FoundationDBClusterSpec{
					Version: Versions.Default.String(),
					DatabaseConfiguration: DatabaseConfiguration{
						RedundancyMode: RedundancyModeDouble,
						RoleCounts: RoleCounts{
							Storage:   5,
							Logs:      3,
							Proxies:   5,
							Resolvers: 1,
						},
					},
					FaultDomain: FoundationDBClusterFaultDomain{
						Key: "foundationdb.org/kubernetes-cluster",
					},
				},
			}

			counts, err := cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts).To(Equal(ProcessCounts{
				Storage:   2,
				Log:       2,
				Stateless: 4,
			}))

			cluster.Spec.ProcessCounts = ProcessCounts{}
			cluster.Spec.FaultDomain.ZoneIndex = 2
			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts).To(Equal(ProcessCounts{
				Storage:   1,
				Log:       1,
				Stateless: 3,
			}))

			cluster.Spec.ProcessCounts = ProcessCounts{}
			cluster.Spec.FaultDomain.ZoneIndex = 1
			cluster.Spec.FaultDomain.ZoneCount = 5
			counts, err = cluster.GetProcessCountsWithDefaults()
			Expect(err).NotTo(HaveOccurred())
			Expect(counts).To(Equal(ProcessCounts{
				Storage:   1,
				Log:       1,
				Stateless: 2,
			}))
		})
	})

	When("getting the default process counts with satellites", func() {
		It("should return the default process counts", func() {
			cluster := &FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "foo",
					Namespace: "default",
				},
				Spec: FoundationDBClusterSpec{
					Version: Versions.Default.String(),
					DatabaseConfiguration: DatabaseConfiguration{
						RedundancyMode: RedundancyModeDouble,
						RoleCounts: RoleCounts{
							Storage:   5,
							Logs:      3,
							Proxies:   5,
							Resolvers: 1,
						},
						Regions: []Region{
							{
								DataCenters: []DataCenter{
									{ID: "dc1", Satellite: 0, Priority: 1},
									{ID: "dc2", Satellite: 1, Priority: 1},
								},
								SatelliteLogs:           2,
								SatelliteRedundancyMode: "one_satellite_double",
							},
							{
								DataCenters: []DataCenter{
									{ID: "dc3", Satellite: 0, Priority: 1},
									{ID: "dc4", Satellite: 1, Priority: 1},
								},
								SatelliteLogs:           2,
								SatelliteRedundancyMode: "one_satellite_double",
							},
						},
					},
				},
			}

			cluster.Spec.DataCenter = "dc1"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       4,
				Stateless: 11,
			}))

			cluster.Spec.DataCenter = "dc2"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Log: 3,
			}))

			cluster.Spec.DataCenter = "dc3"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       4,
				Stateless: 11,
			}))

			cluster.Spec.DataCenter = "dc4"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Log: 3,
			}))

			cluster.Spec.DataCenter = "dc5"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       4,
				Stateless: 11,
			}))

			cluster.Spec.DatabaseConfiguration.Regions = []Region{
				{
					DataCenters: []DataCenter{
						{ID: "dc1", Satellite: 0, Priority: 1},
						{ID: "dc2", Satellite: 1, Priority: 2},
						{ID: "dc3", Satellite: 1, Priority: 1},
					},
					SatelliteLogs:           4,
					SatelliteRedundancyMode: "one_satellite_double",
				},
				{
					DataCenters: []DataCenter{
						{ID: "dc3", Satellite: 0, Priority: 1},
						{ID: "dc2", Satellite: 1, Priority: 1},
						{ID: "dc1", Satellite: 1, Priority: 2},
					},
					SatelliteLogs:           3,
					SatelliteRedundancyMode: "one_satellite_double",
				},
			}

			cluster.Spec.DataCenter = "dc1"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       7,
				Stateless: 11,
			}))

			cluster.Spec.DataCenter = "dc2"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Log: 5,
			}))

			cluster.Spec.DataCenter = "dc3"
			Expect(cluster.GetProcessCountsWithDefaults()).To(Equal(ProcessCounts{
				Storage:   5,
				Log:       8,
				Stateless: 11,
			}))
		})
	})

	When("checking if the process counts are satisfied", func() {
		It("should return if the process counts are satisfied", func() {
			counts := ProcessCounts{Stateless: 5}
			Expect(counts.CountsAreSatisfied(ProcessCounts{Stateless: 5})).To(BeTrue())
			Expect(counts.CountsAreSatisfied(ProcessCounts{Stateless: 6})).To(BeFalse())
			Expect(counts.CountsAreSatisfied(ProcessCounts{Stateless: 0})).To(BeFalse())
			counts = ProcessCounts{Stateless: -1}
			Expect(counts.CountsAreSatisfied(ProcessCounts{Stateless: 0})).To(BeTrue())
			Expect(counts.CountsAreSatisfied(ProcessCounts{Stateless: 5})).To(BeFalse())
		})
	})

	When("setting the process count by name", func() {
		It("should set the process counts by name", func() {
			counts := ProcessCounts{}
			counts.IncreaseCount(ProcessClassStorage, 2)
			Expect(counts.Storage).To(Equal(2))
			Expect(counts.ClusterController).To(Equal(0))
			counts.IncreaseCount(ProcessClassStorage, 3)
			Expect(counts.Storage).To(Equal(5))
			Expect(counts.ClusterController).To(Equal(0))
			counts.IncreaseCount(ProcessClassClusterController, 1)
			Expect(counts.Storage).To(Equal(5))
			Expect(counts.ClusterController).To(Equal(1))
		})
	})

	When("getting desired fault tolerance", func() {
		It("should return the desired fault tolerance", func() {
			cluster := &FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "foo",
					Namespace: "default",
				},
			}

			Expect(cluster.DesiredFaultTolerance()).To(Equal(1))
			Expect(cluster.MinimumFaultDomains()).To(Equal(2))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(3))

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeSingle
			Expect(cluster.DesiredFaultTolerance()).To(Equal(0))
			Expect(cluster.MinimumFaultDomains()).To(Equal(1))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(1))

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeDouble
			Expect(cluster.DesiredFaultTolerance()).To(Equal(1))
			Expect(cluster.MinimumFaultDomains()).To(Equal(2))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(3))

			cluster.Spec.DatabaseConfiguration.UsableRegions = 2
			Expect(cluster.DesiredFaultTolerance()).To(Equal(1))
			Expect(cluster.MinimumFaultDomains()).To(Equal(2))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(9))

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeThreeDataHallFallback
			Expect(cluster.DesiredFaultTolerance()).To(Equal(1))
			Expect(cluster.MinimumFaultDomains()).To(Equal(2))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(5))

			cluster.Spec.DatabaseConfiguration.UsableRegions = 1
			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeThreeDataHall
			Expect(cluster.DesiredFaultTolerance()).To(Equal(2))
			Expect(cluster.MinimumFaultDomains()).To(Equal(3))
			Expect(cluster.DesiredCoordinatorCount()).To(Equal(9))
		})
	})

	When("getting desired database configuration", func() {
		When("the FDB version does support the storage migration", func() {
			var configuration DatabaseConfiguration

			When("no storage migration settings are set", func() {
				BeforeEach(func() {
					cluster := &FoundationDBCluster{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "foo",
							Namespace: "default",
						},
						Spec: FoundationDBClusterSpec{
							Version: "7.1.0",
						},
					}

					configuration = cluster.DesiredDatabaseConfiguration()
				})

				It("should set the all storage migration related values to the defaults", func() {
					Expect(configuration.PerpetualStorageWiggleLocality).To(BeNil())
					Expect(configuration.PerpetualStorageWiggle).To(BeNil())
					Expect(configuration.StorageMigrationType).To(BeNil())
				})

				It(
					"should set the all storage migration related values to the empty defaults",
					func() {
						configurationString, err := configuration.GetConfigurationString()
						Expect(err).NotTo(HaveOccurred())
						Expect(
							configurationString,
						).NotTo(ContainSubstring("storage_migration_type=disabled"))
						Expect(
							configurationString,
						).NotTo(ContainSubstring("perpetual_storage_wiggle"))
						Expect(
							configurationString,
						).NotTo(ContainSubstring("perpetual_storage_wiggle_locality"))
						Expect(
							configurationString,
						).NotTo(ContainSubstring("perpetual_storage_wiggle_engine"))
					},
				)
			})

			When("storage migration settings are set", func() {
				BeforeEach(func() {
					migrationType := StorageMigrationTypeGradual
					cluster := &FoundationDBCluster{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "foo",
							Namespace: "default",
						},
						Spec: FoundationDBClusterSpec{
							Version: "7.1.0",
							DatabaseConfiguration: DatabaseConfiguration{
								StorageMigrationType:           &migrationType,
								PerpetualStorageWiggle:         new(1),
								PerpetualStorageWiggleLocality: nil,
							},
						},
					}

					configuration = cluster.DesiredDatabaseConfiguration()
				})

				It("should return all storage migration related values", func() {
					Expect(configuration.PerpetualStorageWiggleLocality).To(BeNil())
					Expect(configuration.PerpetualStorageWiggle).NotTo(BeNil())
					Expect(*configuration.PerpetualStorageWiggle).To(Equal(1))
					Expect(configuration.StorageMigrationType).NotTo(BeNil())
					Expect(
						*configuration.StorageMigrationType,
					).To(Equal(StorageMigrationTypeGradual))
					Expect(configuration.PerpetualStorageWiggleEngine).To(BeNil())
				})

				It(
					"should set the all storage migration related values to the empty defaults",
					func() {
						configurationString, err := configuration.GetConfigurationString()
						Expect(err).NotTo(HaveOccurred())
						Expect(
							configurationString,
						).To(ContainSubstring("storage_migration_type=gradual"))
						Expect(
							configurationString,
						).To(ContainSubstring("perpetual_storage_wiggle=1"))
						Expect(
							configurationString,
						).NotTo(ContainSubstring("perpetual_storage_wiggle_locality"))
						Expect(
							configurationString,
						).NotTo(ContainSubstring("perpetual_storage_wiggle_engine"))
					},
				)
			})

			When("storage migration settings with perpetual storage engine set", func() {
				BeforeEach(func() {
					migrationType := StorageMigrationTypeGradual
					engine := StorageEngineRocksDbV1
					cluster := &FoundationDBCluster{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "foo",
							Namespace: "default",
						},
						Spec: FoundationDBClusterSpec{
							Version: "7.1.0",
							DatabaseConfiguration: DatabaseConfiguration{
								StorageMigrationType:           &migrationType,
								PerpetualStorageWiggle:         new(1),
								PerpetualStorageWiggleLocality: new("dcid:remote"),
								PerpetualStorageWiggleEngine:   &engine,
							},
						},
					}

					configuration = cluster.DesiredDatabaseConfiguration()
				})

				It("should return all storage migration related values", func() {
					Expect(configuration.PerpetualStorageWiggleLocality).NotTo(BeNil())
					Expect(*configuration.PerpetualStorageWiggleLocality).To(Equal("dcid:remote"))
					Expect(configuration.PerpetualStorageWiggle).NotTo(BeNil())
					Expect(*configuration.PerpetualStorageWiggle).To(Equal(1))
					Expect(configuration.StorageMigrationType).NotTo(BeNil())
					Expect(
						*configuration.StorageMigrationType,
					).To(Equal(StorageMigrationTypeGradual))
					Expect(configuration.PerpetualStorageWiggleEngine).NotTo(BeNil())
					Expect(
						*configuration.PerpetualStorageWiggleEngine,
					).To(Equal(StorageEngineRocksDbV1))
				})

				It(
					"should set the all storage migration related values to the empty defaults",
					func() {
						configurationString, err := configuration.GetConfigurationString()
						Expect(err).NotTo(HaveOccurred())
						Expect(
							configurationString,
						).To(ContainSubstring("storage_migration_type=gradual"))
						Expect(
							configurationString,
						).To(ContainSubstring("perpetual_storage_wiggle=1"))
						Expect(
							configurationString,
						).To(ContainSubstring("perpetual_storage_wiggle_locality=dcid:remote"))
						Expect(
							configurationString,
						).To(ContainSubstring("perpetual_storage_wiggle_engine=ssd-rocksdb-v1"))
					},
				)
			})
		})
	})

	When("parsing the backup status for 6.2", func() {
		It("should be parsed correctly", func() {
			statusFile, err := os.OpenFile(
				filepath.Join("testdata", "fdbbackup_status_6_2.json"),
				os.O_RDONLY,
				os.ModePerm,
			)
			Expect(err).NotTo(HaveOccurred())
			defer statusFile.Close()
			statusDecoder := json.NewDecoder(statusFile)
			status := FoundationDBLiveBackupStatus{}
			err = statusDecoder.Decode(&status)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(FoundationDBLiveBackupStatus{
				DestinationURL:          "blobstore://minio@minio-service:9000/sample-cluster?bucket=fdb-backups",
				SnapshotIntervalSeconds: 864000,
				Status: FoundationDBLiveBackupStatusState{
					Running: true,
					Name:    "Running",
				},
				Restorable: new(false),
				UID:        new("3874300eea1e154e4079530b381f71c3"),
				Tag:        new(DefaultBackupTagBackupTag),
			}))
		})
	})

	coordinators := []ProcessAddress{
		{
			IPAddress: net.ParseIP("127.0.0.1"),
			Port:      4500,
		},
		{
			IPAddress: net.ParseIP("127.0.0.2"),
			Port:      4500,
		},
		{
			IPAddress: net.ParseIP("127.0.0.3"),
			Port:      4500,
		},
	}

	coordinatorsList := []string{
		"127.0.0.1:4500",
		"127.0.0.2:4500",
		"127.0.0.3:4500",
	}

	When("parsing the connection string", func() {
		var str ConnectionString
		var err error
		var input string

		JustBeforeEach(func() {
			str, err = ParseConnectionString(input)
		})

		When("the input is valid", func() {
			BeforeEach(func() {
				input = "test:abcd@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("test"))
				Expect(str.GenerationID).To(Equal("abcd"))
				Expect(str.Coordinators).To(ConsistOf(coordinatorsList))
			})
		})

		When("the input is invalid", func() {
			BeforeEach(func() {
				input = "test:abcd"
			})

			It("should return an error", func() {
				Expect(
					err,
				).To(MatchError(Equal("invalid connection string: test:abcd, could not split string to get generation ID")))
			})
		})

		When("the input has an invalid char", func() {
			BeforeEach(func() {
				input = "te-st:abcd"
			})

			It("should return an error", func() {
				Expect(
					err,
				).To(MatchError(Equal("invalid connection string: te-st:abcd, database description can only contain alphanumeric characters (a-z, A-Z, 0-9) and underscores")))
			})
		})

		When("the input has an empty description", func() {
			BeforeEach(func() {
				input = ":abcd@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500"
			})

			It("should return an error", func() {
				Expect(
					err,
				).To(MatchError(Equal("invalid connection string: :abcd@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500, database description can only contain alphanumeric characters (a-z, A-Z, 0-9) and underscores")))
			})
		})

		When("the input has an empty generation ID", func() {
			BeforeEach(func() {
				input = "test:@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500"
			})

			It("should return an error", func() {
				Expect(
					err,
				).To(MatchError(Equal("invalid connection string: test:@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500, generation ID can only contain alphanumeric characters (a-z, A-Z, 0-9)")))
			})
		})

		When("the input has no coordinators", func() {
			BeforeEach(func() {
				input = "test:abcd@"
			})

			It("should return an error", func() {
				Expect(
					err,
				).To(MatchError(Equal("invalid connection string: test:abcd@, could not parse coordinator address: <nil>, got error: cannot parse empty address")))
			})
		})

		When("the input is valid with a single char description", func() {
			BeforeEach(func() {
				input = "s:abcd@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("s"))
				Expect(str.GenerationID).To(Equal("abcd"))
				Expect(str.Coordinators).To(ConsistOf(coordinatorsList))
			})
		})

		When("the input is valid with multiple underscores", func() {
			BeforeEach(func() {
				input = "fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,100.82.122.125:4500:tls,100.82.76.240:4500:tls"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("fdb_cluster_52v1bpr8"))
				Expect(str.GenerationID).To(Equal("rhUbBjrtyweZBQO1U3Td81zyP9d46yEh"))
				Expect(str.Coordinators).To(ConsistOf([]string{
					"100.82.81.253:4500:tls",
					"100.82.71.5:4500:tls",
					"100.82.119.151:4500:tls",
					"100.82.122.125:4500:tls",
					"100.82.76.240:4500:tls",
				}))
			})
		})

		When("the input is valid with DNS entries", func() {
			BeforeEach(func() {
				input = "fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@coordinator1.test.svc.cluster.local:4500:tls,coordinator2.test.svc.cluster.local:4500:tls,coordinator2.test.svc.cluster.local:4500:tls"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("fdb_cluster_52v1bpr8"))
				Expect(str.GenerationID).To(Equal("rhUbBjrtyweZBQO1U3Td81zyP9d46yEh"))
				Expect(str.Coordinators).To(ConsistOf([]string{
					"coordinator1.test.svc.cluster.local:4500:tls",
					"coordinator2.test.svc.cluster.local:4500:tls",
					"coordinator2.test.svc.cluster.local:4500:tls",
				}))
			})
		})

		When("the input is valid with IPv6 entries", func() {
			BeforeEach(func() {
				input = "fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@[0100::2]:4500:tls,[0100::3]:4500:tls,[0100::4]:4500:tls"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("fdb_cluster_52v1bpr8"))
				Expect(str.GenerationID).To(Equal("rhUbBjrtyweZBQO1U3Td81zyP9d46yEh"))
				Expect(str.Coordinators).To(ConsistOf([]string{
					"[100::2]:4500:tls",
					"[100::3]:4500:tls",
					"[100::4]:4500:tls",
				}))
			})
		})

		When("the input is valid with IPv6 and IPv4 entries", func() {
			BeforeEach(func() {
				input = "fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,[0100::3]:4500:tls,[0100::4]:4500:tls"
			})

			It("should be parsed correctly", func() {
				Expect(err).NotTo(HaveOccurred())
				Expect(str.DatabaseName).To(Equal("fdb_cluster_52v1bpr8"))
				Expect(str.GenerationID).To(Equal("rhUbBjrtyweZBQO1U3Td81zyP9d46yEh"))
				Expect(str.Coordinators).To(ConsistOf([]string{
					"100.82.81.253:4500:tls",
					"100.82.71.5:4500:tls",
					"100.82.119.151:4500:tls",
					"[100::3]:4500:tls",
					"[100::4]:4500:tls",
				}))
			})
		})
	})

	DescribeTable("sanitize connection string description", func(input string, expected string) {
		Expect(SanitizeConnectionStringDescription(input)).To(Equal(expected))
	},
		Entry("without hyphen", "test", "test"),
		Entry("with hyphen", "test-string", "test_string"),
	)

	When("formatting the connection string", func() {
		It("should be formatted correctly", func() {
			str := ConnectionString{
				DatabaseName: "test",
				GenerationID: "abcd",
				Coordinators: coordinatorsList,
			}
			Expect(str.String()).To(Equal("test:abcd@127.0.0.1:4500,127.0.0.2:4500,127.0.0.3:4500"))
		})
	})

	When("generating the connection ID from the connection string", func() {
		It("should be formatted correctly", func() {
			str := ConnectionString{
				DatabaseName: "test",
				GenerationID: "abcd",
				Coordinators: coordinatorsList,
			}
			err := str.GenerateNewGenerationID()
			Expect(err).NotTo(HaveOccurred())
			Expect(len(str.GenerationID)).To(Equal(32))
		})
	})

	When("checking the coordinators for the connection string", func() {
		It("should return the correct list of coordinators", func() {
			str := ConnectionString{
				DatabaseName: "test",
				GenerationID: "abcd",
				Coordinators: coordinatorsList,
			}
			Expect(str.HasCoordinators(coordinators)).To(BeTrue())
			// We have to copy the slice to prevent to modify the original slice
			// See: https://golang.org/ref/spec#Appending_and_copying_slices
			newCoord := make([]ProcessAddress, len(coordinators))
			copy(newCoord, coordinators)
			rand.Shuffle(len(newCoord), func(i, j int) {
				newCoord[i], newCoord[j] = newCoord[j], newCoord[i]
			})
			Expect(str.HasCoordinators(newCoord)).To(BeTrue())
			newCoord = make([]ProcessAddress, len(coordinators), len(coordinators)+1)
			copy(newCoord, coordinators)
			newCoord = append(
				newCoord,
				ProcessAddress{IPAddress: net.ParseIP("127.0.0.4"), Port: 4500},
			)
			Expect(str.HasCoordinators(newCoord)).To(BeFalse())
			newCoord = make([]ProcessAddress, len(coordinators))
			copy(newCoord, coordinators)
			newCoord = append(
				newCoord[:2],
				ProcessAddress{IPAddress: net.ParseIP("127.0.0.4"), Port: 4500},
			)
			Expect(str.HasCoordinators(newCoord)).To(BeFalse())
			Expect(str.HasCoordinators(newCoord[:2])).To(BeFalse())
		})
	})

	When("getting the cluster database configuration", func() {
		var cluster *FoundationDBCluster

		When("the version supports grv and commit proxies", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "foo",
						Namespace: "default",
					},
					Spec: FoundationDBClusterSpec{
						DatabaseConfiguration: DatabaseConfiguration{
							RedundancyMode: RedundancyModeDouble,
							StorageEngine:  StorageEngineSSD,
							RoleCounts: RoleCounts{
								Storage: 5,
								Logs:    4,
								Proxies: 5,
							},
						},
						Version: "7.0.0",
					},
				}
			})

			It("should be parsed correctly when proxies are set", func() {
				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          4,
						Proxies:       5,
						CommitProxies: 0,
						GrvProxies:    0,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))

				cluster.Spec = FoundationDBClusterSpec{
					Version: "7.0.0",
				}

				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          3,
						Proxies:       3,
						CommitProxies: 0,
						GrvProxies:    0,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))
			})

			It("should be parsed correctly when no proxies are set", func() {
				cluster.Spec.DatabaseConfiguration.Proxies = 0
				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          4,
						Proxies:       3,
						CommitProxies: 0,
						GrvProxies:    0,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))
			})

			It("should be parsed correctly when only grv_proxies are set", func() {
				cluster.Spec.DatabaseConfiguration.Proxies = 0
				cluster.Spec.DatabaseConfiguration.GrvProxies = 4
				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          4,
						Proxies:       0,
						CommitProxies: 2,
						GrvProxies:    4,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))
			})

			It("should be parsed correctly when only grv_proxies are set", func() {
				cluster.Spec.DatabaseConfiguration.Proxies = 0
				cluster.Spec.DatabaseConfiguration.CommitProxies = 4
				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          4,
						Proxies:       0,
						CommitProxies: 4,
						GrvProxies:    1,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))
			})

			It("should be parsed correctly when both grv_proxies/commit_proxies are set", func() {
				cluster.Spec.DatabaseConfiguration.Proxies = 0
				cluster.Spec.DatabaseConfiguration.CommitProxies = 4
				cluster.Spec.DatabaseConfiguration.GrvProxies = 4
				Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
					RedundancyMode: RedundancyModeDouble,
					StorageEngine:  StorageEngineSSD2,
					UsableRegions:  1,
					RoleCounts: RoleCounts{
						Logs:          4,
						Proxies:       0,
						CommitProxies: 4,
						GrvProxies:    4,
						Resolvers:     1,
						LogRouters:    -1,
						RemoteLogs:    -1,
					},
				}))
			})

			It(
				"should be parsed correctly when both grv_proxies/commit_proxies and proxies are set",
				func() {
					cluster.Spec.DatabaseConfiguration.Proxies = 12
					cluster.Spec.DatabaseConfiguration.CommitProxies = 4
					cluster.Spec.DatabaseConfiguration.GrvProxies = 4
					Expect(cluster.DesiredDatabaseConfiguration()).To(Equal(DatabaseConfiguration{
						RedundancyMode: RedundancyModeDouble,
						StorageEngine:  StorageEngineSSD2,
						UsableRegions:  1,
						RoleCounts: RoleCounts{
							Logs:          4,
							Proxies:       0,
							CommitProxies: 4,
							GrvProxies:    4,
							Resolvers:     1,
							LogRouters:    -1,
							RemoteLogs:    -1,
						},
					}))
				},
			)
		})
	})

	When("getting the configuration string", func() {
		It("should be parsed correctly", func() {
			configuration := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				StorageEngine:  StorageEngineSSD,
				UsableRegions:  1,
				RoleCounts: RoleCounts{
					Logs:          5,
					Proxies:       1,
					CommitProxies: 4,
					GrvProxies:    2,
				},
			}
			// This check is not version dependent
			Expect(configuration.AreSeparatedProxiesConfigured()).To(BeTrue())
			Expect(
				configuration.GetConfigurationString(),
			).To(Equal("double ssd usable_regions=1 logs=5 resolvers=0 log_routers=0 remote_logs=0 commit_proxies=4 grv_proxies=2 regions=[]"))

			configuration.Regions = []Region{{
				DataCenters: []DataCenter{{
					ID:        "iad",
					Priority:  1,
					Satellite: 0,
				}},
				SatelliteLogs: 2,
			}}
			Expect(
				configuration.GetConfigurationString(),
			).To(Equal("double ssd usable_regions=1 logs=5 resolvers=0 log_routers=0 remote_logs=0 commit_proxies=4 grv_proxies=2 regions=[{\\\"datacenters\\\":[{\\\"id\\\":\\\"iad\\\",\\\"priority\\\":1}],\\\"satellite_logs\\\":2}]"))
			configuration.Regions = nil
			configuration.LogSpill = 3
			Expect(
				configuration.GetConfigurationString(),
			).To(Equal("double ssd usable_regions=1 logs=5 resolvers=0 log_routers=0 remote_logs=0 commit_proxies=4 grv_proxies=2 log_spill:=3 regions=[]"))
		})

		When("CommitProxies and GrvProxies are not configured", func() {
			configuration := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				StorageEngine:  StorageEngineSSD,
				UsableRegions:  1,
				RoleCounts: RoleCounts{
					Logs:    5,
					Proxies: 1,
				},
			}
			It("should be parsed correctly", func() {
				Expect(
					configuration.GetConfigurationString(),
				).To(Equal("double ssd usable_regions=1 logs=5 resolvers=0 log_routers=0 remote_logs=0 proxies=1 regions=[]"))
			})

			It("should have no proxies configured", func() {
				Expect(configuration.AreSeparatedProxiesConfigured()).To(BeFalse())
				Expect(configuration.GetProxiesString()).To(Equal(" proxies=1"))
			})
		})

		When("CommitProxies and GrvProxies are configured but not proxies", func() {
			configuration := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				StorageEngine:  StorageEngineSSD,
				UsableRegions:  1,
				RoleCounts: RoleCounts{
					Logs:          5,
					CommitProxies: 2,
					GrvProxies:    1,
				},
			}

			It("should have separated proxies configured with FDB > 7.0.0", func() {
				Expect(configuration.AreSeparatedProxiesConfigured()).To(BeTrue())
				Expect(
					configuration.GetProxiesString(),
				).To(Equal(" commit_proxies=2 grv_proxies=1"))
				Expect(
					configuration.GetConfigurationString(),
				).To(Equal("double ssd usable_regions=1 logs=5 resolvers=0 log_routers=0 remote_logs=0 commit_proxies=2 grv_proxies=1 regions=[]"))
			})
		})
	})

	When("changing the redundancy mode", func() {
		It("should return the new redundancy mode", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
			}
			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeTriple,
			}
			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeTriple,
			}))
		})
	})

	When("enabling fearless DR", func() {
		It("should return the new fearless config", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("changing to fearless dr without initial regions", func() {
		It("should return the fearless config", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("enabling a single region without initial regions", func() {
		It("should return the new redundancy mode", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("disabling fearless DR", func() {
		It("should return new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("disabling fearless DR and switch the dc", func() {
		It("should return the new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc2",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("disabling and clearing regions", func() {
		It("should return the new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 0,
							},
							{
								ID:        "dc4",
								Priority:  1,
								Satellite: 1,
							},
						},
						SatelliteLogs:           3,
						SatelliteRedundancyMode: "one_satellite_double",
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("changing the primary DC with a single region", func() {
		It("should return the new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("changing the primary DC with multiple regions", func() {
		It("should return the new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 0,
							},
						},
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 0,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 0,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 0,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	When("changing multiple DCs", func() {
		It("should return the new configuration", func() {
			currentConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 0,
							},
						},
					},
				},
			}

			finalConfig := DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc4",
								Priority: 0,
							},
						},
					},
				},
			}

			nextConfig := currentConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: -1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  1,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc4",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc4",
								Priority: -1,
							},
						},
					},
				},
			}))
			Expect(nextConfig).NotTo(Equal(finalConfig))

			nextConfig = nextConfig.GetNextConfigurationChange(finalConfig)
			Expect(nextConfig).To(Equal(DatabaseConfiguration{
				RedundancyMode: RedundancyModeDouble,
				UsableRegions:  2,
				Regions: []Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc3",
								Priority: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc4",
								Priority: 0,
							},
						},
					},
				},
			}))
			Expect(nextConfig).To(Equal(finalConfig))
		})
	})

	Context("Normalize cluster spec", func() {
		When("log routers are missing", func() {
			It("should set the correct value (-1) for log routers", func() {
				spec := DatabaseConfiguration{}
				spec.RemoteLogs = 9
				normalized := spec.NormalizeConfiguration(&FoundationDBCluster{})
				Expect(normalized.LogRouters).To(Equal(-1))
				Expect(normalized.RemoteLogs).To(Equal(9))
			})
		})

		When("the DC order is incorrect", func() {
			It("should correct the order", func() {
				spec := DatabaseConfiguration{
					Regions: []Region{
						{
							DataCenters: []DataCenter{
								{
									ID:       "dc1",
									Priority: 1,
								},
								{
									ID:        "dc1a",
									Priority:  1,
									Satellite: 1,
								},
								{
									ID:        "dc1b",
									Priority:  2,
									Satellite: 1,
								},
							},
						},
						{
							DataCenters: []DataCenter{
								{
									ID:        "dc2a",
									Priority:  2,
									Satellite: 1,
								},
								{
									ID:       "dc2",
									Priority: 1,
								},
								{
									ID:        "dc2b",
									Priority:  0,
									Satellite: 1,
								},
							},
						},
					},
				}
				normalized := spec.NormalizeConfiguration(&FoundationDBCluster{})
				Expect(normalized.Regions).To(Equal([]Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 1,
							},
							{
								ID:        "dc1b",
								Priority:  2,
								Satellite: 1,
							},
							{
								ID:        "dc1a",
								Priority:  1,
								Satellite: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
							{
								ID:        "dc2a",
								Priority:  2,
								Satellite: 1,
							},
							{
								ID:        "dc2b",
								Priority:  0,
								Satellite: 1,
							},
						},
					},
				}))
			})
		})

		When("the region order is incorrect", func() {
			It("should return the correct order", func() {
				spec := DatabaseConfiguration{
					Regions: []Region{
						{
							DataCenters: []DataCenter{
								{
									ID:       "dc1",
									Priority: 0,
								},
								{
									ID:        "dc1a",
									Priority:  2,
									Satellite: 1,
								},
								{
									ID:        "dc1b",
									Priority:  1,
									Satellite: 1,
								},
							},
						},
						{
							DataCenters: []DataCenter{
								{
									ID:       "dc2",
									Priority: 1,
								},
								{
									ID:        "dc2a",
									Priority:  1,
									Satellite: 1,
								},
								{
									ID:        "dc2b",
									Priority:  0,
									Satellite: 1,
								},
							},
						},
					},
				}
				normalized := spec.NormalizeConfiguration(&FoundationDBCluster{})
				Expect(normalized.Regions).To(Equal([]Region{
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc2",
								Priority: 1,
							},
							{
								ID:        "dc2a",
								Priority:  1,
								Satellite: 1,
							},
							{
								ID:        "dc2b",
								Priority:  0,
								Satellite: 1,
							},
						},
					},
					{
						DataCenters: []DataCenter{
							{
								ID:       "dc1",
								Priority: 0,
							},
							{
								ID:        "dc1a",
								Priority:  2,
								Satellite: 1,
							},
							{
								ID:        "dc1b",
								Priority:  1,
								Satellite: 1,
							},
						},
					},
				}))
			})
		})
	})

	When("the process address is parsed", func() {
		type testCase struct {
			input        string
			expectedAddr ProcessAddress
			expectedStr  string
			err          error
		}

		DescribeTable("should print the correct string",
			func(tc testCase) {
				address, err := ParseProcessAddress(tc.input)
				if err == nil {
					Expect(err).NotTo(HaveOccurred())
					Expect(address).To(Equal(tc.expectedAddr))
					Expect(address.String()).To(Equal(tc.expectedStr))
				} else {
					// When an error has happened we don't have to check the result
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(Equal(tc.err.Error()))
				}
			},
			Entry("IPv4 with TLS flag",
				testCase{
					input: "127.0.0.1:4500:tls",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      4500,
						Flags:     map[string]bool{"tls": true},
					},
					expectedStr: "127.0.0.1:4500:tls",
					err:         nil,
				}),
			Entry("IPv4 without TLS flag",
				testCase{
					input: "127.0.0.1:4500",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      4500,
						Flags:     nil,
					},
					expectedStr: "127.0.0.1:4500",
					err:         nil,
				}),
			Entry("IPv4 without port and TLS flag",
				testCase{
					input: "127.0.0.1",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      0,
						Flags:     nil,
					},
					expectedStr: "127.0.0.1",
					err:         nil,
				}),
			Entry("IPv6 with TLS flag",
				testCase{
					input: "[::1]:4500:tls",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      4500,
						Flags:     map[string]bool{"tls": true},
					},
					expectedStr: "[::1]:4500:tls",
					err:         nil,
				}),
			Entry("IPv6 without TLS flag",
				testCase{
					input: "[::1]:4500",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      4500,
						Flags:     nil,
					},
					expectedStr: "[::1]:4500",
					err:         nil,
				}),
			Entry("IPv6 without port and TLS flag",
				testCase{
					input: "::1",
					expectedAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      0,
						Flags:     nil,
					},
					expectedStr: "::1",
					err:         nil,
				}),
			Entry("IPv6 with bad port",
				testCase{
					input: "[::1]:bad",
					err:   fmt.Errorf("strconv.Atoi: parsing \"bad\": invalid syntax"),
				}),
			Entry("IPv4 with bad port",
				testCase{
					input: "127.0.0.1:bad",
					err:   fmt.Errorf("strconv.Atoi: parsing \"bad\": invalid syntax"),
				}),
			Entry("host name",
				testCase{
					input: "operator-test-1-storage-1.operator-test-1.my-ns.svc.cluster.local:4500",
					expectedAddr: ProcessAddress{
						StringAddress: "operator-test-1-storage-1.operator-test-1.my-ns.svc.cluster.local",
						Port:          4500,
						Flags:         nil,
					},
					expectedStr: "operator-test-1-storage-1.operator-test-1.my-ns.svc.cluster.local:4500",
					err:         nil,
				}),
			Entry("IP from host name",
				testCase{
					input: "127.0.0.1:4501(fromHostname)",
					expectedAddr: ProcessAddress{
						IPAddress:    net.ParseIP("127.0.0.1"),
						Port:         4501,
						Flags:        nil,
						FromHostname: true,
					},
					expectedStr: "127.0.0.1:4501(fromHostname)",
					err:         nil,
				}),
			Entry("DNS entry with port and flag",
				testCase{
					input: "host.example.org:4500:tls",
					expectedAddr: ProcessAddress{
						StringAddress: "host.example.org",
						Port:          4500,
						Flags:         map[string]bool{"tls": true},
					},
					expectedStr: "host.example.org:4500:tls",
					err:         nil,
				}),
			Entry("DNS entry with port",
				testCase{
					input: "host.example.org:4500",
					expectedAddr: ProcessAddress{
						StringAddress: "host.example.org",
						Port:          4500,
						Flags:         nil,
					},
					expectedStr: "host.example.org:4500",
					err:         nil,
				}),
			Entry("DNS entry without port",
				testCase{
					input: "host.example.org",
					expectedAddr: ProcessAddress{
						StringAddress: "host.example.org",
						Port:          0,
						Flags:         nil,
					},
					expectedStr: "host.example.org",
					err:         nil,
				}),
		)
	})

	When("printing a process address", func() {
		type testCase struct {
			processAddr ProcessAddress
			expected    string
		}

		DescribeTable("should print the correct string",
			func(tc testCase) {
				Expect(tc.processAddr.String()).To(Equal(tc.expected))

			},
			Entry("IPv6 with TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      4500,
						Flags:     map[string]bool{"tls": true},
					},
					expected: "[::1]:4500:tls",
				}),
			Entry("IPv6 with without TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      4500,
						Flags:     map[string]bool{},
					},
					expected: "[::1]:4500",
				}),
			Entry("IPv6 with without port and TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("::1"),
						Port:      0,
						Flags:     map[string]bool{},
					},
					expected: "::1",
				}),
			Entry("IPv4 with TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      4500,
						Flags:     map[string]bool{"tls": true},
					},
					expected: "127.0.0.1:4500:tls",
				}),
			Entry("IPv4 with without TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      4500,
						Flags:     map[string]bool{},
					},
					expected: "127.0.0.1:4500",
				}),
			Entry("IPv4 with without port and TLS flag",
				testCase{
					processAddr: ProcessAddress{
						IPAddress: net.ParseIP("127.0.0.1"),
						Port:      0,
						Flags:     map[string]bool{},
					},
					expected: "127.0.0.1",
				}),
			Entry("With a placeholder",
				testCase{
					processAddr: ProcessAddress{
						StringAddress: "$POD_IP",
						Port:          4500,
						Flags:         map[string]bool{},
					},
					expected: "$POD_IP:4500",
				}),
		)
	})

	When("a process group is being removed", func() {
		It("should remove the process group", func() {
			cluster := &FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name: "sample-cluster",
				},
			}
			Expect(cluster.ProcessGroupIsBeingRemoved("storage-1")).To(BeFalse())

			cluster.Spec.ProcessGroupsToRemove = []ProcessGroupID{"log-1"}
			Expect(cluster.ProcessGroupIsBeingRemoved("storage-1")).To(BeFalse())
			Expect(cluster.ProcessGroupIsBeingRemoved("log-1")).To(BeTrue())
			cluster.Spec.ProcessGroupsToRemove = nil

			cluster.Spec.ProcessGroupsToRemoveWithoutExclusion = []ProcessGroupID{"log-1"}
			Expect(cluster.ProcessGroupIsBeingRemoved("storage-1")).To(BeFalse())
			Expect(cluster.ProcessGroupIsBeingRemoved("log-1")).To(BeTrue())
			cluster.Spec.ProcessGroupsToRemoveWithoutExclusion = nil
		})
	})

	When("checking the reconciliation for a cluster", func() {
		var createCluster func() *FoundationDBCluster

		When("the cluster supports grv and commit proxies", func() {
			BeforeEach(func() {
				createCluster = func() *FoundationDBCluster {
					return &FoundationDBCluster{
						ObjectMeta: metav1.ObjectMeta{
							Name:       "sample-cluster",
							Namespace:  "default",
							Generation: 2,
						},
						Spec: FoundationDBClusterSpec{
							Version:               "7.0.0",
							DatabaseConfiguration: DatabaseConfiguration{},
						},
						Status: FoundationDBClusterStatus{
							Health: ClusterHealth{
								Available: true,
								Healthy:   true,
							},
							RequiredAddresses: RequiredAddressSet{
								NonTLS: true,
							},
							DatabaseConfiguration: DatabaseConfiguration{
								RedundancyMode: RedundancyModeDouble,
								StorageEngine:  StorageEngineSSD2,
								UsableRegions:  1,
								RoleCounts: RoleCounts{
									Logs:          3,
									Proxies:       3,
									GrvProxies:    0,
									CommitProxies: 0,
									Resolvers:     1,
									LogRouters:    -1,
									RemoteLogs:    -1,
								},
							},
							Generations: ClusterGenerationStatus{
								Reconciled: 1,
							},
							ProcessGroups: []*ProcessGroupStatus{
								{ProcessGroupID: "storage-1", ProcessClass: "storage"},
								{ProcessGroupID: "storage-2", ProcessClass: "storage"},
								{ProcessGroupID: "storage-3", ProcessClass: "storage"},
								{ProcessGroupID: "stateless-1", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-2", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-3", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-4", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-5", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-6", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-7", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-8", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-9", ProcessClass: "stateless"},
								{ProcessGroupID: "log-1", ProcessClass: "log"},
								{ProcessGroupID: "log-2", ProcessClass: "log"},
								{ProcessGroupID: "log-3", ProcessClass: "log"},
								{ProcessGroupID: "log-4", ProcessClass: "log"},
							},
							Configured: true,
						},
					}
				}
			})

			It("should return the correct status", func() {
				cluster := createCluster()

				result, err := cluster.CheckReconciliation(log)
				Expect(result).To(BeTrue())
				Expect(err).NotTo(HaveOccurred())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))

				cluster = createCluster()
				cluster.Status.Configured = false
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:               1,
					NeedsConfigurationChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups = append(
					cluster.Status.ProcessGroups,
					&ProcessGroupStatus{ProcessGroupID: "storage-5", ProcessClass: "storage"},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:  1,
					NeedsShrink: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups = cluster.Status.ProcessGroups[1:]
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 1,
					NeedsGrow:  2,
				}))

				cluster = createCluster()
				cluster.Status.Health.Available = false
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:          1,
					DatabaseUnavailable: 2,
				}))

				cluster = createCluster()
				cluster.Spec.DatabaseConfiguration.StorageEngine = "ssd-1"
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:               1,
					NeedsConfigurationChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.HasIncorrectConfigMap = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:             1,
					NeedsMonitorConfUpdate: 2,
				}))

				cluster = createCluster()
				cluster.Status.RequiredAddresses.TLS = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        1,
					HasExtraListeners: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:  1,
					NeedsShrink: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				cluster.Status.ProcessGroups[0].UpdateCondition(ResourcesTerminating, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        2,
					HasPendingRemoval: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				cluster.Status.ProcessGroups[0].SetExclude()
				cluster.Status.ProcessGroups[0].UpdateCondition(IncorrectCommandLine, true)
				cluster.Status.ProcessGroups[0].UpdateCondition(ResourcesTerminating, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        2,
					HasPendingRemoval: 2,
				}))

				cluster = createCluster()
				cluster.Status.HasIncorrectServiceConfig = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:         1,
					NeedsServiceUpdate: 2,
				}))

				cluster = createCluster()
				cluster.Status.NeedsNewCoordinators = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:             1,
					NeedsCoordinatorChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups[0].UpdateCondition(IncorrectCommandLine, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:          1,
					HasUnhealthyProcess: 2,
					NeedsBounce:         2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1"},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:                    1,
					NeedsLockConfigurationChanges: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1"},
				)
				cluster.Status.Locks.DenyList = []string{"dc1", "dc2"}
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1", Allow: true},
				)
				cluster.Status.Locks.DenyList = []string{"dc1", "dc2"}
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:                    1,
					NeedsLockConfigurationChanges: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1", Allow: true},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))
			})
		})

		When("the cluster does not support grv and commit proxies", func() {
			BeforeEach(func() {
				createCluster = func() *FoundationDBCluster {
					return &FoundationDBCluster{
						ObjectMeta: metav1.ObjectMeta{
							Name:       "sample-cluster",
							Namespace:  "default",
							Generation: 2,
						},
						Spec: FoundationDBClusterSpec{
							Version:               Versions.Default.String(),
							DatabaseConfiguration: DatabaseConfiguration{},
						},
						Status: FoundationDBClusterStatus{
							Health: ClusterHealth{
								Available: true,
								Healthy:   true,
							},
							RequiredAddresses: RequiredAddressSet{
								NonTLS: true,
							},
							DatabaseConfiguration: DatabaseConfiguration{
								RedundancyMode: RedundancyModeDouble,
								StorageEngine:  StorageEngineSSD2,
								UsableRegions:  1,
								RoleCounts: RoleCounts{
									Logs:          3,
									Proxies:       3,
									GrvProxies:    0,
									CommitProxies: 0,
									Resolvers:     1,
									LogRouters:    -1,
									RemoteLogs:    -1,
								},
							},
							Generations: ClusterGenerationStatus{
								Reconciled: 1,
							},
							ProcessGroups: []*ProcessGroupStatus{
								{ProcessGroupID: "storage-1", ProcessClass: "storage"},
								{ProcessGroupID: "storage-2", ProcessClass: "storage"},
								{ProcessGroupID: "storage-3", ProcessClass: "storage"},
								{ProcessGroupID: "stateless-1", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-2", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-3", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-4", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-5", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-6", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-7", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-8", ProcessClass: "stateless"},
								{ProcessGroupID: "stateless-9", ProcessClass: "stateless"},
								{ProcessGroupID: "log-1", ProcessClass: "log"},
								{ProcessGroupID: "log-2", ProcessClass: "log"},
								{ProcessGroupID: "log-3", ProcessClass: "log"},
								{ProcessGroupID: "log-4", ProcessClass: "log"},
							},
							Configured: true,
						},
					}
				}
			})

			It("should return the correct status", func() {
				cluster := createCluster()

				result, err := cluster.CheckReconciliation(log)
				Expect(result).To(BeTrue())
				Expect(err).NotTo(HaveOccurred())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))

				cluster = createCluster()
				cluster.Status.Configured = false
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:               1,
					NeedsConfigurationChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups = append(
					cluster.Status.ProcessGroups,
					&ProcessGroupStatus{ProcessGroupID: "storage-5", ProcessClass: "storage"},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:  1,
					NeedsShrink: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups = cluster.Status.ProcessGroups[1:]
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 1,
					NeedsGrow:  2,
				}))

				cluster = createCluster()
				cluster.Status.Health.Available = false
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:          1,
					DatabaseUnavailable: 2,
				}))

				cluster = createCluster()
				cluster.Spec.DatabaseConfiguration.StorageEngine = "ssd-1"
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:               1,
					NeedsConfigurationChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.HasIncorrectConfigMap = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:             1,
					NeedsMonitorConfUpdate: 2,
				}))

				cluster = createCluster()
				cluster.Status.RequiredAddresses.TLS = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        1,
					HasExtraListeners: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:  1,
					NeedsShrink: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				cluster.Status.ProcessGroups[0].UpdateCondition(ResourcesTerminating, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        2,
					HasPendingRemoval: 2,
				}))

				cluster = createCluster()
				cluster.Spec.ProcessCounts.Storage = 2
				cluster.Status.ProcessGroups[0].MarkForRemoval()
				cluster.Status.ProcessGroups[0].SetExclude()
				cluster.Status.ProcessGroups[0].UpdateCondition(IncorrectCommandLine, true)
				cluster.Status.ProcessGroups[0].UpdateCondition(ResourcesTerminating, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:        2,
					HasPendingRemoval: 2,
				}))

				cluster = createCluster()
				cluster.Status.HasIncorrectServiceConfig = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:         1,
					NeedsServiceUpdate: 2,
				}))

				cluster = createCluster()
				cluster.Status.NeedsNewCoordinators = true
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:             1,
					NeedsCoordinatorChange: 2,
				}))

				cluster = createCluster()
				cluster.Status.ProcessGroups[0].UpdateCondition(IncorrectCommandLine, true)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:          1,
					HasUnhealthyProcess: 2,
					NeedsBounce:         2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1"},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:                    1,
					NeedsLockConfigurationChanges: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1"},
				)
				cluster.Status.Locks.DenyList = []string{"dc1", "dc2"}
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1", Allow: true},
				)
				cluster.Status.Locks.DenyList = []string{"dc1", "dc2"}
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeFalse())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled:                    1,
					NeedsLockConfigurationChanges: 2,
				}))

				cluster = createCluster()
				cluster.Spec.LockOptions.DenyList = append(
					cluster.Spec.LockOptions.DenyList,
					LockDenyListEntry{ID: "dc1", Allow: true},
				)
				result, err = cluster.CheckReconciliation(log)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(BeTrue())
				Expect(cluster.Status.Generations).To(Equal(ClusterGenerationStatus{
					Reconciled: 2,
				}))
			})
		})

	})

	When("getting the process settings", func() {
		It("should return the correct settings", func() {
			cluster := &FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Processes: map[ProcessClass]ProcessSettings{
						ProcessClassGeneral: {
							PodTemplate: &corev1.PodTemplateSpec{
								ObjectMeta: metav1.ObjectMeta{
									Labels: map[string]string{"test-label": "label1"},
								},
							},
							CustomParameters: FoundationDBCustomParameters{"test_knob=value1"},
						},
						ProcessClassStorage: {
							PodTemplate: &corev1.PodTemplateSpec{
								ObjectMeta: metav1.ObjectMeta{
									Labels: map[string]string{"test-label": "label2"},
								},
							},
						},
						ProcessClassStateless: {
							PodTemplate: &corev1.PodTemplateSpec{
								ObjectMeta: metav1.ObjectMeta{
									Labels: map[string]string{"test-label": "label3"},
								},
							},
						},
					},
				},
			}
			settings := cluster.GetProcessSettings(ProcessClassStorage)
			Expect(
				settings.PodTemplate.Labels,
			).To(Equal(map[string]string{"test-label": "label2"}))
			Expect(
				settings.CustomParameters,
			).To(Equal(FoundationDBCustomParameters{"test_knob=value1"}))
		})
	})

	When("getting the lock options", func() {
		It("should return the correct lock options", func() {
			cluster := &FoundationDBCluster{}

			Expect(
				cluster.GetLockPrefix(),
			).To(Equal("\xff\x02/org.foundationdb.kubernetes-operator"))
			Expect(cluster.GetLockDuration()).To(Equal(10 * time.Minute))

			var disabled = true
			cluster.Spec.LockOptions.DisableLocks = &disabled
			Expect(cluster.ShouldUseLocks()).To(BeFalse())
			disabled = false
			Expect(cluster.ShouldUseLocks()).To(BeTrue())
			cluster.Spec.LockOptions.DisableLocks = nil

			cluster.Spec.LockOptions.LockKeyPrefix = "\xfe/locks"
			Expect(cluster.GetLockPrefix()).To(Equal("\xfe/locks"))

			cluster.Spec.LockOptions.DisableLocks = nil
			Expect(cluster.ShouldUseLocks()).To(BeFalse())

			cluster.Spec.FaultDomain.ZoneCount = 3
			Expect(cluster.ShouldUseLocks()).To(BeTrue())

			cluster.Spec.FaultDomain.ZoneCount = 0
			Expect(cluster.ShouldUseLocks()).To(BeFalse())

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeThreeDataHall
			Expect(cluster.ShouldUseLocks()).To(BeTrue())

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeThreeDataHallFallback
			Expect(cluster.ShouldUseLocks()).To(BeTrue())

			cluster.Spec.DatabaseConfiguration.RedundancyMode = RedundancyModeDouble
			Expect(cluster.ShouldUseLocks()).To(BeFalse())

			cluster.Spec.DatabaseConfiguration.Regions = []Region{
				{},
				{},
			}
			Expect(cluster.ShouldUseLocks()).To(BeTrue())

			duration := 60
			cluster.Spec.LockOptions.LockDurationMinutes = &duration
			Expect(cluster.GetLockDuration()).To(Equal(60 * time.Minute))
		})
	})

	When("getting the condition timestamp", func() {
		It("should return the correct timestamp", func() {
			status := &ProcessGroupStatus{}

			timestamp := time.Now().Unix()
			status.ProcessGroupConditions = append(
				status.ProcessGroupConditions,
				&ProcessGroupCondition{
					ProcessGroupConditionType: MissingProcesses,
					Timestamp:                 timestamp,
				},
			)

			result := status.GetConditionTime(MissingProcesses)
			Expect(result).NotTo(BeNil())
			Expect(*result).To(Equal(timestamp))
			Expect(status.GetConditionTime(IncorrectConfigMap)).To(BeNil())
		})
	})

	Describe("filter by condition", func() {
		var status []*ProcessGroupStatus
		BeforeEach(func() {
			status = make([]*ProcessGroupStatus, 0, 5)
			status = append(status, &ProcessGroupStatus{
				ProcessGroupID: "storage-1",
			})
			status = append(status, &ProcessGroupStatus{
				ProcessGroupID: "storage-2",
				ProcessGroupConditions: []*ProcessGroupCondition{
					NewProcessGroupCondition(IncorrectCommandLine),
				},
			})
			status = append(status, &ProcessGroupStatus{
				ProcessGroupID: "storage-3",
				ProcessGroupConditions: []*ProcessGroupCondition{
					NewProcessGroupCondition(IncorrectPodSpec),
				},
			})
			status = append(status, &ProcessGroupStatus{
				ProcessGroupID: "storage-4",
				ProcessGroupConditions: []*ProcessGroupCondition{
					NewProcessGroupCondition(IncorrectCommandLine),
					NewProcessGroupCondition(IncorrectPodSpec),
				},
			})
			status = append(status, &ProcessGroupStatus{
				ProcessGroupID: "storage-5",
				ProcessGroupConditions: []*ProcessGroupCondition{
					NewProcessGroupCondition(IncorrectCommandLine),
				},
				RemovalTimestamp: &metav1.Time{Time: time.Now()},
			})
		})

		Context("with a single condition", func() {
			It("should return the process groups with that condition", func() {
				groups := FilterByCondition(status, IncorrectCommandLine, false)
				Expect(groups).To(Equal([]ProcessGroupID{"storage-2", "storage-4", "storage-5"}))
			})
		})

		When("ignoring removed processes", func() {
			It("should return the process groups with that condition", func() {
				groups := FilterByCondition(status, IncorrectCommandLine, true)
				Expect(groups).To(Equal([]ProcessGroupID{"storage-2", "storage-4"}))
			})
		})

		Context("with a mix of required and forbidden conditions", func() {
			It("should return the process groups that match all rules", func() {
				groups := FilterByConditions(
					status,
					map[ProcessGroupConditionType]bool{
						IncorrectCommandLine: true,
						IncorrectPodSpec:     false,
					},
					false,
				)
				Expect(groups).To(Equal([]ProcessGroupID{"storage-2", "storage-5"}))
			})
		})
	})

	When("getting the process address and port", func() {
		type testCase struct {
			processNumber int
			tls           bool
			expectedPort  int
		}

		DescribeTable("Generate the port correctly",
			func(tc testCase) {
				Expect(GetProcessPort(tc.processNumber, tc.tls)).To(Equal(tc.expectedPort))
			},
			Entry("test first process no tls",
				testCase{
					1,
					true,
					4500,
				}),
			Entry("test first process with tls",
				testCase{
					1,
					false,
					4501,
				}),
			Entry("test second process no tls",
				testCase{
					2,
					true,
					4502,
				}),
			Entry("test third process no tls",
				testCase{
					2,
					false,
					4503,
				}),
		)
	})

	When("adding StorageServerPerDisk", func() {
		type testCase struct {
			ValuesToAdd                   []int
			ExpectedLen                   int
			ExpectedStorageServersPerDisk []int
		}

		DescribeTable("should generate the status correctly",
			func(tc testCase) {
				status := FoundationDBClusterStatus{
					StorageServersPerDisk: []int{},
				}

				for _, val := range tc.ValuesToAdd {
					status.AddServersPerDisk(val, ProcessClassStorage)
				}

				Expect(len(status.StorageServersPerDisk)).To(BeNumerically("==", tc.ExpectedLen))
				Expect(status.StorageServersPerDisk).To(Equal(tc.ExpectedStorageServersPerDisk))
			},
			Entry("Add missing element",
				testCase{
					ValuesToAdd:                   []int{1},
					ExpectedLen:                   1,
					ExpectedStorageServersPerDisk: []int{1},
				}),
			Entry("Duplicates should only inserted once",
				testCase{
					ValuesToAdd:                   []int{1, 1},
					ExpectedLen:                   1,
					ExpectedStorageServersPerDisk: []int{1},
				}),
			Entry("Multiple elements should be added",
				testCase{
					ValuesToAdd:                   []int{1, 2},
					ExpectedLen:                   2,
					ExpectedStorageServersPerDisk: []int{1, 2},
				}),
		)
	})

	When("adding LogServersPerDisk", func() {
		type testCase struct {
			ValuesToAdd               []int
			ExpectedLen               int
			ExpectedLogServersPerDisk []int
		}

		DescribeTable("should generate the status correctly",
			func(tc testCase) {
				status := FoundationDBClusterStatus{
					LogServersPerDisk: []int{},
				}

				for _, val := range tc.ValuesToAdd {
					status.AddServersPerDisk(val, ProcessClassLog)
				}

				Expect(len(status.LogServersPerDisk)).To(BeNumerically("==", tc.ExpectedLen))
				Expect(status.LogServersPerDisk).To(Equal(tc.ExpectedLogServersPerDisk))
			},
			Entry("Add missing element",
				testCase{
					ValuesToAdd:               []int{1},
					ExpectedLen:               1,
					ExpectedLogServersPerDisk: []int{1},
				}),
			Entry("Duplicates should only inserted once",
				testCase{
					ValuesToAdd:               []int{1, 1},
					ExpectedLen:               1,
					ExpectedLogServersPerDisk: []int{1},
				}),
			Entry("Multiple elements should be added",
				testCase{
					ValuesToAdd:               []int{1, 2},
					ExpectedLen:               2,
					ExpectedLogServersPerDisk: []int{1, 2},
				}),
		)
	})

	When("adding addresses to a process group", func() {
		type testCase struct {
			initialProcessGroup  ProcessGroupStatus
			inputAddresses       []string
			keepOldAddresses     bool
			expectedProcessGroup ProcessGroupStatus
		}

		DescribeTable("should add or ignore the addresses",
			func(tc testCase) {
				tc.initialProcessGroup.AddAddresses(tc.inputAddresses, tc.keepOldAddresses)
				Expect(tc.expectedProcessGroup).To(Equal(tc.initialProcessGroup))

			},
			Entry("Empty input address",

				testCase{
					initialProcessGroup: ProcessGroupStatus{Addresses: []string{
						"1.1.1.1",
					}},
					inputAddresses: nil,
					expectedProcessGroup: ProcessGroupStatus{Addresses: []string{
						"1.1.1.1",
					}},
				}),
			Entry("New Pod IP",
				testCase{
					initialProcessGroup: ProcessGroupStatus{Addresses: []string{
						"1.1.1.1",
					}},
					inputAddresses: []string{
						"2.2.2.2",
					},
					expectedProcessGroup: ProcessGroupStatus{Addresses: []string{
						"2.2.2.2",
					}},
				}),
			Entry("New Pod IP and keep old addresses",
				testCase{
					initialProcessGroup: ProcessGroupStatus{
						Addresses: []string{
							"1.1.1.1",
						},
					},
					inputAddresses: []string{
						"2.2.2.2",
					},
					keepOldAddresses: true,
					expectedProcessGroup: ProcessGroupStatus{Addresses: []string{
						"1.1.1.1",
						"2.2.2.2",
					}},
				}),
		)
	})

	When("parsing the addresses from the process commandline", func() {
		type testCase struct {
			cmdline  string
			expected []ProcessAddress
		}

		DescribeTable("should add or ignore the addresses",
			func(tc testCase) {
				res, err := ParseProcessAddressesFromCmdline(tc.cmdline)
				Expect(err).NotTo(HaveOccurred())
				Expect(len(res)).To(BeNumerically("==", len(tc.expected)))
				Expect(res).To(Equal(tc.expected))
			},
			Entry("Only no-tls",
				testCase{
					cmdline: "/usr/bin/fdbserver --class=stateless --cluster_file=/var/fdb/data/fdb.cluster --datadir=/var/fdb/data --locality_instance_id=stateless-9 --locality_machineid=machine1 --locality_zoneid=zone1 --logdir=/var/log/fdb-trace-logs --loggroup=test --public_address=1.2.3.4:4501 --seed_cluster_file=/var/dynamic-conf/fdb.cluster",
					expected: []ProcessAddress{
						{
							IPAddress: net.ParseIP("1.2.3.4"),
							Port:      4501,
						},
					},
				}),
			Entry("Only TLS",
				testCase{
					cmdline: "/usr/bin/fdbserver --class=stateless --cluster_file=/var/fdb/data/fdb.cluster --datadir=/var/fdb/data --locality_instance_id=stateless-9 --locality_machineid=machine1 --locality_zoneid=zone1 --logdir=/var/log/fdb-trace-logs --loggroup=test --public_address=1.2.3.4:4500:tls --seed_cluster_file=/var/dynamic-conf/fdb.cluster",
					expected: []ProcessAddress{
						{
							IPAddress: net.ParseIP("1.2.3.4"),
							Port:      4500,
							Flags:     map[string]bool{"tls": true},
						},
					},
				}),
			Entry("TLS IPv6",
				testCase{
					cmdline: "/usr/bin/fdbserver --class=stateless --cluster_file=/var/fdb/data/fdb.cluster --datadir=/var/fdb/data --locality_instance_id=stateless-9 --locality_machineid=machine1 --locality_zoneid=zone1 --logdir=/var/log/fdb-trace-logs --loggroup=test --public_address=[::1]:4500:tls --seed_cluster_file=/var/dynamic-conf/fdb.cluster",
					expected: []ProcessAddress{
						{
							IPAddress: net.ParseIP("::1"),
							Port:      4500,
							Flags: map[string]bool{
								"tls": true,
							},
						},
					},
				}),
			Entry("TLS and no-TLS",
				testCase{
					cmdline: "/usr/bin/fdbserver --class=stateless --cluster_file=/var/fdb/data/fdb.cluster --datadir=/var/fdb/data --locality_instance_id=stateless-9 --locality_machineid=machine1 --locality_zoneid=zone1 --logdir=/var/log/fdb-trace-logs --loggroup=test --public_address=1.2.3.4:4501,1.2.3.4:4500:tls --seed_cluster_file=/var/dynamic-conf/fdb.cluster",
					expected: []ProcessAddress{
						{
							IPAddress: net.ParseIP("1.2.3.4"),
							Port:      4501,
						},
						{
							IPAddress: net.ParseIP("1.2.3.4"),
							Port:      4500,
							Flags: map[string]bool{
								"tls": true,
							},
						},
					},
				}),
		)
	})

	When("checking if a process is eligible as coordinator candidate", func() {
		type testCase struct {
			cluster  *FoundationDBCluster
			pClass   ProcessClass
			expected bool
		}

		DescribeTable("should return if the process class is eligible",
			func(tc testCase) {
				Expect(tc.cluster.IsEligibleAsCandidate(tc.pClass)).To(Equal(tc.expected))
			},
			Entry("storage class without any configuration is eligible",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassStorage,
					expected: true,
				}),
			Entry("log class without any configuration is eligible",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassLog,
					expected: true,
				}),
			Entry("transaction class without any configuration is eligible",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassTransaction,
					expected: true,
				}),
			Entry("stateless class without any configuration is not eligible",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassStateless,
					expected: false,
				}),
			Entry("cluster controller class without any configuration is not eligible",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassClusterController,
					expected: false,
				}),
			Entry("storage class with only storage classes is eligible",
				testCase{
					cluster: &FoundationDBCluster{
						Spec: FoundationDBClusterSpec{
							CoordinatorSelection: []CoordinatorSelectionSetting{
								{
									ProcessClass: ProcessClassStorage,
									Priority:     1,
								},
							},
						},
					},
					pClass:   ProcessClassStorage,
					expected: true,
				}),
			Entry("log class with only storage classes is not eligible",
				testCase{
					cluster: &FoundationDBCluster{
						Spec: FoundationDBClusterSpec{
							CoordinatorSelection: []CoordinatorSelectionSetting{
								{
									ProcessClass: ProcessClassStorage,
									Priority:     1,
								},
							},
						},
					},
					pClass:   ProcessClassLog,
					expected: false,
				}),
		)
	})

	When("getting the priority of a process class", func() {
		type testCase struct {
			cluster  *FoundationDBCluster
			pClass   ProcessClass
			expected int
		}

		DescribeTable("should return the expected process class",
			func(tc testCase) {
				Expect(tc.cluster.GetClassCandidatePriority(tc.pClass)).To(Equal(tc.expected))
			},
			Entry("storage class without any configuration returns lowest priority",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassStorage,
					expected: 0,
				}),
			Entry("log class without any configuration default priority",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassLog,
					expected: 1,
				}),
			Entry("transaction class without any configuration default priority",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassTransaction,
					expected: 1,
				}),
			Entry("stateless class without any configuration default priority",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassStateless,
					expected: 0,
				}),
			Entry("cluster controller class without any configuration default priority",
				testCase{
					cluster:  &FoundationDBCluster{},
					pClass:   ProcessClassClusterController,
					expected: 0,
				}),
			Entry("storage class with only storage classes returns 10 as priority",
				testCase{
					cluster: &FoundationDBCluster{
						Spec: FoundationDBClusterSpec{
							CoordinatorSelection: []CoordinatorSelectionSetting{
								{
									ProcessClass: ProcessClassStorage,
									Priority:     10,
								},
							},
						},
					},
					pClass:   ProcessClassStorage,
					expected: 10,
				}),
			Entry("log class with only storage classes returns default priority",
				testCase{
					cluster: &FoundationDBCluster{
						Spec: FoundationDBClusterSpec{
							CoordinatorSelection: []CoordinatorSelectionSetting{
								{
									ProcessClass: ProcessClassStorage,
									Priority:     0,
								},
							},
						},
					},
					pClass:   ProcessClassLog,
					expected: 1,
				}),
		)
	})

	Describe("checking for explicit listen address", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{}
		})

		It("is not required for a default cluster", func() {
			Expect(cluster.NeedsExplicitListenAddress()).To(BeTrue())
		})

		It("is required with a service as the public IP", func() {
			source := PublicIPSourceService
			cluster.Spec.Routing.PublicIPSource = &source
			Expect(cluster.NeedsExplicitListenAddress()).To(BeTrue())
		})

		It("is required with a pod as the public IP", func() {
			source := PublicIPSourcePod
			cluster.Spec.Routing.PublicIPSource = &source
			Expect(cluster.NeedsExplicitListenAddress()).To(BeTrue())
		})

		It("is required with the flag set to true", func() {
			cluster.Spec.UseExplicitListenAddress = new(true)
			Expect(cluster.NeedsExplicitListenAddress()).To(BeTrue())
		})

		It("is not required with the flag set to false", func() {
			cluster.Spec.UseExplicitListenAddress = new(false)
			Expect(cluster.NeedsExplicitListenAddress()).To(BeFalse())
		})
	})

	When("checking whether the process group should be skipped or not", func() {
		type testCase struct {
			cluster  *FoundationDBCluster
			pStatus  *ProcessGroupStatus
			expected bool
		}

		DescribeTable(
			"should return the expected result",
			func(tc testCase) {
				Expect(tc.cluster.SkipProcessGroup(tc.pStatus)).To(Equal(tc.expected))
			},
			Entry("nil process group should be skipped",
				testCase{
					cluster:  &FoundationDBCluster{},
					pStatus:  nil,
					expected: true,
				}),
			Entry("process group without condition should not be skipped",
				testCase{
					cluster:  &FoundationDBCluster{},
					pStatus:  &ProcessGroupStatus{},
					expected: false,
				}),
			Entry("process group with a different condition should not be skipped",
				testCase{
					cluster: &FoundationDBCluster{},
					pStatus: &ProcessGroupStatus{
						ProcessGroupConditions: []*ProcessGroupCondition{
							{
								ProcessGroupConditionType: PodFailing,
								Timestamp:                 time.Now().Unix(),
							},
						},
					},
					expected: false,
				}),
			Entry(
				"process group with a pending condition for only a few seconds should not be skipped",
				testCase{
					cluster: &FoundationDBCluster{},
					pStatus: &ProcessGroupStatus{
						ProcessGroupConditions: []*ProcessGroupCondition{
							{
								ProcessGroupConditionType: PodPending,
								Timestamp:                 time.Now().Unix(),
							},
						},
					},
					expected: false,
				},
			),
			Entry("process group with a pending condition for multiple minutes should be skipped",
				testCase{
					cluster: &FoundationDBCluster{},
					pStatus: &ProcessGroupStatus{
						ProcessGroupConditions: []*ProcessGroupCondition{
							{
								ProcessGroupConditionType: PodPending,
								Timestamp:                 time.Now().Add(-15 * time.Minute).Unix(),
							},
						},
					},
					expected: true,
				}),
		)
	})

	When("checking if the process group needs a replacement", func() {
		var processGroup *ProcessGroupStatus
		var failureCondition ProcessGroupConditionType
		var failureTime int64
		var oldTimestamp int64

		BeforeEach(func() {
			processGroup = &ProcessGroupStatus{ProcessGroupID: "storage-1", ProcessClass: "storage"}
			oldTimestamp = time.Now().Add(-1 * time.Hour).Unix()
		})

		JustBeforeEach(func() {
			failureCondition, failureTime = processGroup.NeedsReplacement(60, 60)
		})

		Context("with no conditions", func() {
			It("should not need replacement", func() {
				Expect(failureTime).To(BeZero())
				Expect(failureCondition).To(Equal(ProcessGroupConditionType("")))
			})
		})

		Context("with a process group that went missing after the window", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingProcesses, true)
			})

			It("should not need replacement", func() {
				Expect(failureTime).To(BeZero())
				Expect(failureCondition).To(Equal(ProcessGroupConditionType("")))
			})
		})

		Context("with a process group that went missing before the window", func() {
			var targetTimestamp int64
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingProcesses, true)
				targetTimestamp = time.Now().Add(-1 * time.Hour).Unix()
				processGroup.ProcessGroupConditions[0].Timestamp = targetTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", targetTimestamp))
				Expect(failureCondition).To(Equal(MissingProcesses))
			})
		})

		Context("with multiple conditions that could trigger a replacement", func() {
			var targetTimestamp int64
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingProcesses, true)
				processGroup.UpdateCondition(PodFailing, true)
				targetTimestamp = time.Now().Add(-1 * time.Hour).Unix()
				processGroup.ProcessGroupConditions[0].Timestamp = targetTimestamp
				processGroup.ProcessGroupConditions[1].Timestamp = targetTimestamp - 60
			})

			It("should use the older timestamp", func() {
				Expect(failureTime).To(BeNumerically("==", targetTimestamp-60))
				Expect(failureCondition).To(Equal(PodFailing))
			})
		})

		Context("with a process group that failed", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(PodFailing, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(PodFailing))
			})
		})

		When("process group is in the missing Pod state", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingPod, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(MissingPod))
			})
		})

		When("process group is in the missing PVC state", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingPVC, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(MissingPVC))
			})
		})

		When("process group is in the missing Service state", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(MissingService, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(MissingService))
			})
		})

		When("process group is in the Pod pending state", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(PodPending, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(PodPending))
			})
		})

		When("process group is excluded without being marked for removal", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(ProcessIsMarkedAsExcluded, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should need replacement", func() {
				Expect(failureTime).To(BeNumerically("==", oldTimestamp))
				Expect(failureCondition).To(Equal(ProcessIsMarkedAsExcluded))
			})
		})

		Context("with a process group that had the wrong command line", func() {
			BeforeEach(func() {
				processGroup.UpdateCondition(IncorrectCommandLine, true)
				processGroup.ProcessGroupConditions[0].Timestamp = oldTimestamp
			})

			It("should not need replacement", func() {
				Expect(failureTime).To(BeZero())
				Expect(failureCondition).To(Equal(ProcessGroupConditionType("")))
			})
		})
	})

	When("using the database configuration  to fail over", func() {
		When("using a single region cluster", func() {
			var cluster *FoundationDBCluster

			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						DatabaseConfiguration: DatabaseConfiguration{
							Regions: []Region{
								{
									DataCenters: []DataCenter{
										{
											ID:       "test",
											Priority: 1,
										},
									},
								},
							},
						},
					},
				}
			})

			It("should return the same configuration", func() {
				config := cluster.Spec.DatabaseConfiguration.FailOver()
				Expect(config).To(Equal(cluster.Spec.DatabaseConfiguration))
			})
		})

		When("using a multi region cluster", func() {
			var cluster *FoundationDBCluster

			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						DatabaseConfiguration: DatabaseConfiguration{
							Regions: []Region{
								{
									DataCenters: []DataCenter{
										{
											ID:       "primary",
											Priority: 1,
										},
										{
											ID:        "primary-sat",
											Priority:  1,
											Satellite: 1,
										},
										{
											ID:        "remote-sat",
											Priority:  0,
											Satellite: 1,
										},
									},
								},
								{
									DataCenters: []DataCenter{
										{
											ID:       "remote",
											Priority: 0,
										},
										{
											ID:        "remote-sat",
											Priority:  1,
											Satellite: 1,
										},
										{
											ID:        "primary-sat",
											Priority:  0,
											Satellite: 1,
										},
									},
								},
							},
						},
					},
				}

			})

			It("should change the priority", func() {
				expected := DatabaseConfiguration{
					Regions: []Region{
						{
							DataCenters: []DataCenter{
								{
									ID:       "primary",
									Priority: 0,
								},
								{
									ID:        "primary-sat",
									Priority:  1,
									Satellite: 1,
								},
								{
									ID:        "remote-sat",
									Priority:  0,
									Satellite: 1,
								},
							},
						},
						{
							DataCenters: []DataCenter{
								{
									ID:       "remote",
									Priority: 1,
								},
								{
									ID:        "remote-sat",
									Priority:  1,
									Satellite: 1,
								},
								{
									ID:        "primary-sat",
									Priority:  0,
									Satellite: 1,
								},
							},
						},
					},
				}

				config := cluster.Spec.DatabaseConfiguration.FailOver()
				Expect(config).To(Equal(expected))
				// The cluster config should not be changed
				Expect(cluster.Spec.DatabaseConfiguration).NotTo(Equal(expected))
			})
		})
	})

	Describe("routing configuration", func() {
		var cluster *FoundationDBCluster
		BeforeEach(func() {
			cluster = &FoundationDBCluster{}
		})

		When("FoundationDB supports DNS in the cluster file", func() {
			When("checking whether we need a headless service", func() {
				It("should always return true as the default is using DNS", func() {
					Expect(cluster.NeedsHeadlessService()).To(BeTrue())

					cluster.Spec.Routing.HeadlessService = new(true)
					Expect(cluster.NeedsHeadlessService()).To(BeTrue())
				})

				It("can be overridden by the DNS in cluster file setting", func() {
					cluster.Spec.Routing.HeadlessService = new(false)
					cluster.Spec.Routing.UseDNSInClusterFile = new(true)
					Expect(cluster.NeedsHeadlessService()).To(BeTrue())
				})

				It("can be overridden by the DNS in locality setting", func() {
					cluster.Spec.Routing.HeadlessService = new(false)
					Expect(cluster.NeedsHeadlessService()).To(BeTrue())
				})
			})

			When("checking whether we use DNS in the cluster file", func() {
				It("respects the value in the flag", func() {
					Expect(cluster.UseDNSInClusterFile()).To(BeTrue())

					cluster.Spec.Routing.UseDNSInClusterFile = new(false)
					Expect(cluster.UseDNSInClusterFile()).To(BeFalse())
				})
			})

			When("checking whether we use DNS in the locality fields", func() {
				It("respects the value in the flag", func() {
					cluster.Spec.Routing.UseDNSInClusterFile = new(false)
					Expect(cluster.DefineDNSLocalityFields()).To(BeFalse())

					cluster.Spec.Routing.DefineDNSLocalityFields = new(true)
					Expect(cluster.DefineDNSLocalityFields()).To(BeTrue())
				})

				It("can be overridden by the DNS in cluster file setting", func() {
					cluster.Spec.Routing.DefineDNSLocalityFields = new(false)
					cluster.Spec.Routing.UseDNSInClusterFile = new(true)
					Expect(cluster.DefineDNSLocalityFields()).To(BeTrue())
				})
			})

			When("getting the DNS domain", func() {
				It("allows overrides in the spec", func() {
					Expect(cluster.GetDNSDomain()).To(Equal("cluster.local"))
					suffix := "cluster.example"
					cluster.Spec.Routing.DNSDomain = &suffix
					Expect(cluster.GetDNSDomain()).To(Equal(suffix))
				})
			})
		})
	})

	When("getting the zone variable name", func() {
		DescribeTable("it returns the env var name that carries the zone ID",
			func(faultDomain FoundationDBClusterFaultDomain, expected string) {
				cluster := &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{FaultDomain: faultDomain},
				}
				Expect(cluster.GetZoneVariableName()).To(Equal(expected))
			},
			Entry("when FaultDomain is unset, defaults to EnvNameZoneID",
				FoundationDBClusterFaultDomain{}, EnvNameZoneID),
			Entry("when FaultDomain is set but ValueFrom not $-prefixed, defaults to EnvNameZoneID",
				FoundationDBClusterFaultDomain{
					Key:       "kubernetes.io/hostname",
					ValueFrom: "spec.nodeName",
				},
				EnvNameZoneID),
			Entry("when FaultDomain is set and ValueFrom is $-prefixed, strips the $",
				FoundationDBClusterFaultDomain{
					Key:       "foo.com/rack",
					ValueFrom: "$NODE_LABEL_FOO_COM_RACK",
				},
				"NODE_LABEL_FOO_COM_RACK"),
		)
	})

	When("checking if the process group must be replaced", func() {
		DescribeTable("it should return to correct update strategy",
			func(cluster *FoundationDBCluster, processGroup *ProcessGroupStatus, expected bool) {
				Expect(cluster.NeedsReplacement(processGroup)).To(Equal(expected))
			},
			Entry("Default update strategy storage process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: "",
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassStorage,
				},
				false,
			),
			Entry("Default update strategy log process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: "",
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassTransaction,
				},
				true,
			),
			Entry("Update strategy all storage process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyReplacement,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassStorage,
				},
				true,
			),
			Entry("Update strategy all log process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyReplacement,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassTransaction,
				},
				true,
			),
			Entry("Update strategy transaction system storage process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyTransactionReplacement,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassStorage,
				},
				false,
			),
			Entry("Update strategy transaction system log process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyTransactionReplacement,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassTransaction,
				},
				true,
			),
			Entry("Update strategy delete storage process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyDelete,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassStorage,
				},
				false,
			),
			Entry("Update strategy delete log process",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						AutomationOptions: FoundationDBClusterAutomationOptions{
							PodUpdateStrategy: PodUpdateStrategyDelete,
						},
					},
				},
				&ProcessGroupStatus{
					ProcessClass: ProcessClassTransaction,
				},
				false,
			),
		)
	})

	When("getting the removal list", func() {
		var cluster *FoundationDBCluster
		var processGroupsToRemove, result []ProcessGroupID

		BeforeEach(func() {
			cluster = &FoundationDBCluster{
				Status: FoundationDBClusterStatus{
					ProcessGroups: []*ProcessGroupStatus{
						{
							ProcessGroupID: "test-1",
						},
						{
							ProcessGroupID: "test-2",
						},
						{
							ProcessGroupID: "test-3",
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			result = cluster.GetProcessGroupsToRemove(processGroupsToRemove)
		})

		When("removing a non existing process group ID", func() {
			BeforeEach(func() {
				processGroupsToRemove = []ProcessGroupID{"test-4"}
			})

			It("should return an empty list", func() {
				Expect(result).To(HaveLen(0))
			})
		})

		When("removing an existing process group ID", func() {
			BeforeEach(func() {
				processGroupsToRemove = []ProcessGroupID{"test-1"}
			})

			It("should contain the provided process group", func() {
				Expect(result).To(ConsistOf(ProcessGroupID("test-1")))
			})

			When("the process group is already marked for removal", func() {
				BeforeEach(func() {
					cluster.Status.ProcessGroups[0].MarkForRemoval()
				})

				It("should return an empty list", func() {
					Expect(result).To(HaveLen(0))
				})
			})

			When("another process group is already marked for removal", func() {
				BeforeEach(func() {
					cluster.Status.ProcessGroups[1].MarkForRemoval()
				})

				It("should return an empty list", func() {
					Expect(result).To(ConsistOf(ProcessGroupID("test-1")))
				})
			})
		})
	})

	When("getting the removal list without exclusion", func() {
		var cluster *FoundationDBCluster
		var processGroupsToRemove, result []ProcessGroupID

		BeforeEach(func() {
			cluster = &FoundationDBCluster{
				Status: FoundationDBClusterStatus{
					ProcessGroups: []*ProcessGroupStatus{
						{
							ProcessGroupID: "test-1",
						},
						{
							ProcessGroupID: "test-2",
						},
						{
							ProcessGroupID: "test-3",
						},
					},
				},
			}
		})

		JustBeforeEach(func() {
			result = cluster.GetProcessGroupsToRemoveWithoutExclusion(processGroupsToRemove)
		})

		When("removing a non existing process group ID", func() {
			BeforeEach(func() {
				processGroupsToRemove = []ProcessGroupID{"test-4"}
			})

			It("should return an empty list", func() {
				Expect(result).To(HaveLen(0))
			})
		})

		When("removing an existing process group ID", func() {
			BeforeEach(func() {
				processGroupsToRemove = []ProcessGroupID{"test-1"}
			})

			It("should contain the provided process group", func() {
				Expect(result).To(ConsistOf(ProcessGroupID("test-1")))
			})

			When("the process group is already marked for removal", func() {
				BeforeEach(func() {
					cluster.Status.ProcessGroups[0].MarkForRemoval()
				})

				It("should contain the provided process group", func() {
					Expect(result).To(ConsistOf(ProcessGroupID("test-1")))
				})

				When("the process group is also excluded", func() {
					BeforeEach(func() {
						cluster.Status.ProcessGroups[0].SetExclude()
					})

					It("should return an empty list", func() {
						Expect(result).To(HaveLen(0))
					})
				})
			})

			When("another process group is already marked for removal and excluded", func() {
				BeforeEach(func() {
					cluster.Status.ProcessGroups[1].MarkForRemoval()
					cluster.Status.ProcessGroups[1].SetExclude()
				})

				It("should return an empty list", func() {
					Expect(result).To(ConsistOf(ProcessGroupID("test-1")))
				})
			})
		})
	})

	When("adding a process to the removal list", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{}
		})

		When("removing with exclusion", func() {
			When("a np process group is already included in the list", func() {
				It("should add the process group to the removal list", func() {
					removals := []ProcessGroupID{"test1"}
					cluster.AddProcessGroupsToRemovalList(removals)
					Expect(cluster.Spec.ProcessGroupsToRemove).To(ContainElements(removals))
					Expect(len(cluster.Spec.ProcessGroupsToRemove)).To(Equal(len(removals)))
					Expect(len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion)).To(Equal(0))
				})
			})

			When("a process group is already included in the list", func() {
				BeforeEach(func() {
					cluster.Spec.ProcessGroupsToRemove = append(
						cluster.Spec.ProcessGroupsToRemove,
						"test1",
					)
				})

				It("should only add the missing process groups", func() {
					Expect(
						cluster.Spec.ProcessGroupsToRemove,
					).To(ContainElements(ProcessGroupID("test1")))
					removals := []ProcessGroupID{"test1", "test2"}
					cluster.AddProcessGroupsToRemovalList(removals)
					Expect(cluster.Spec.ProcessGroupsToRemove).To(ContainElements(removals))
					Expect(len(cluster.Spec.ProcessGroupsToRemove)).To(Equal(len(removals)))
					Expect(len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion)).To(Equal(0))
				})
			})
		})

		When("removing without exclusion", func() {
			When("a process group is not already included in the list", func() {
				It("should add the process group to the removal list", func() {
					removals := []ProcessGroupID{"test1"}
					cluster.AddProcessGroupsToRemovalWithoutExclusionList(removals)
					Expect(
						cluster.Spec.ProcessGroupsToRemoveWithoutExclusion,
					).To(ContainElements(removals))
					Expect(
						len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion),
					).To(Equal(len(removals)))
					Expect(len(cluster.Spec.ProcessGroupsToRemove)).To(Equal(0))
				})
			})

			When("a process group is already included in the list", func() {
				BeforeEach(func() {
					cluster.Spec.ProcessGroupsToRemoveWithoutExclusion = append(
						cluster.Spec.ProcessGroupsToRemoveWithoutExclusion,
						"test1",
					)
					Expect(
						cluster.Spec.ProcessGroupsToRemoveWithoutExclusion,
					).To(ContainElements(ProcessGroupID("test1")))
				})

				It("should only add the missing process groups", func() {
					removals := []ProcessGroupID{"test1", "test2"}
					cluster.AddProcessGroupsToRemovalWithoutExclusionList(removals)
					Expect(
						cluster.Spec.ProcessGroupsToRemoveWithoutExclusion,
					).To(ContainElements(removals))
					Expect(
						len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion),
					).To(Equal(len(removals)))
					Expect(len(cluster.Spec.ProcessGroupsToRemove)).To(Equal(0))
				})
			})

			When("a process group is already included in the with exclusion list", func() {
				BeforeEach(func() {
					cluster.Spec.ProcessGroupsToRemove = append(
						cluster.Spec.ProcessGroupsToRemove,
						"test1",
					)
					Expect(
						cluster.Spec.ProcessGroupsToRemove,
					).To(ContainElements(ProcessGroupID("test1")))
					Expect(len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion)).To(Equal(0))
				})

				It("should only add the missing process groups", func() {
					removals := []ProcessGroupID{"test1", "test2"}
					cluster.AddProcessGroupsToRemovalWithoutExclusionList(removals)
					Expect(
						cluster.Spec.ProcessGroupsToRemoveWithoutExclusion,
					).To(ContainElements(removals))
					Expect(
						len(cluster.Spec.ProcessGroupsToRemoveWithoutExclusion),
					).To(Equal(len(removals)))
					Expect(len(cluster.Spec.ProcessGroupsToRemove)).To(Equal(1))
				})
			})
		})
	})

	When("validating a cluster", func() {
		DescribeTable(
			"validates process group surplus limits",
			func(limitsYAML string, redundancyMode RedundancyMode, strategy PodUpdateStrategy, expectedError string) {
				strategyYAML := ""
				if strategy != "" {
					strategyYAML = fmt.Sprintf("\n    podUpdateStrategy: %q", strategy)
				}
				manifest := fmt.Sprintf(`spec:
  version: %s
  databaseConfiguration:
    storage_engine: ssd-2
    redundancy_mode: %q
  automationOptions:%s
    maxSurplusProcessGroups: %s
`, Versions.Default.String(), redundancyMode, strategyYAML, limitsYAML)
				cluster := &FoundationDBCluster{}
				decoder := yamlutil.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 1024)
				Expect(decoder.Decode(cluster)).To(Succeed())
				if expectedError == "" {
					Expect(cluster.Validate(nil)).To(Succeed())
					return
				}
				Expect(cluster.Validate(nil)).To(MatchError(ContainSubstring(expectedError)))
			},
			Entry("zero storage and positive transaction limits with the default update strategy",
				"{storage: 0, log: 2}", RedundancyModeUnset, PodUpdateStrategy(""), ""),
			Entry(
				"the default update strategy requires positive transaction capacity",
				"{log: 0}",
				RedundancyModeUnset,
				PodUpdateStrategy(""),
				"maxSurplusProcessGroups[log] must be positive when podUpdateStrategy replaces the process class",
			),
			Entry(
				"explicit transaction replacement requires positive capacity",
				"{log: 0}",
				RedundancyModeUnset,
				PodUpdateStrategyTransactionReplacement,
				"maxSurplusProcessGroups[log] must be positive when podUpdateStrategy replaces the process class",
			),
			Entry(
				"replacing all classes requires positive storage capacity",
				"{storage: 0}",
				RedundancyModeUnset,
				PodUpdateStrategyReplacement,
				"maxSurplusProcessGroups[storage] must be positive when podUpdateStrategy replaces the process class",
			),
			Entry("deleting pods permits zero allowances when fault tolerance is positive",
				"{storage: 0, log: 0}", RedundancyModeUnset, PodUpdateStrategyDelete, ""),
			Entry(
				"zero allowance is invalid without fault tolerance even when deleting pods",
				"{storage: 0}",
				RedundancyModeSingle,
				PodUpdateStrategyDelete,
				"maxSurplusProcessGroups[storage] must be positive when desired fault tolerance is zero",
			),
			Entry("positive allowances permit replacements without fault tolerance",
				"{storage: 1, log: 1}", RedundancyModeSingle, PodUpdateStrategyReplacement, ""),
			Entry("negative limits are invalid",
				"{storage: -1}", RedundancyModeUnset, PodUpdateStrategy(""),
				"maxSurplusProcessGroups[storage] must be nonnegative"),
			Entry("unknown classes cannot silently leave the intended class uncapped",
				"{storag: 1}", RedundancyModeUnset, PodUpdateStrategy(""),
				"maxSurplusProcessGroups[storag] is not a supported process class"),
			Entry("the general template class is not an allocatable process class",
				"{general: 1}", RedundancyModeUnset, PodUpdateStrategy(""),
				"maxSurplusProcessGroups[general] is not a supported process class"),
		)

		DescribeTable("it should return if the cluster is valid",
			func(cluster *FoundationDBCluster, expected error) {
				if expected == nil {
					Expect(cluster.Validate(nil)).NotTo(HaveOccurred())
					return
				}
				Expect(cluster.Validate(nil)).To(Equal(expected))
			},
			Entry("valid cluster spec",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
					},
				},
				nil,
			),
			Entry("using valid storage engine",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineRocksDbV1,
						},
					},
				},
				nil,
			),
			Entry("using valid coordinator selection",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineRocksDbV1,
						},
						CoordinatorSelection: []CoordinatorSelectionSetting{
							{
								ProcessClass: ProcessClassStorage,
							},
							{
								ProcessClass: ProcessClassLog,
							},
							{
								ProcessClass: ProcessClassCoordinator,
							},
							{
								ProcessClass: ProcessClassTransaction,
							},
						},
					},
				},
				nil,
			),
			Entry("using invalid coordinator selection",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineRocksDbV1,
						},
						CoordinatorSelection: []CoordinatorSelectionSetting{
							{
								ProcessClass: ProcessClassStorage,
							},
							{
								ProcessClass: ProcessClassLog,
							},
							{
								ProcessClass: ProcessClassCoordinator,
							},
							{
								ProcessClass: ProcessClassTransaction,
							},
							{
								ProcessClass: ProcessClassStateless,
							},
						},
					},
				},
				fmt.Errorf("stateless is not a valid process class for coordinators"),
			),
			Entry(
				"multiple validations",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineShardedRocksDB,
						},
						CoordinatorSelection: []CoordinatorSelectionSetting{
							{
								ProcessClass: ProcessClassStateless,
							},
						},
					},
				},
				fmt.Errorf(
					"storage engine ssd-sharded-rocksdb is not supported on version 7.1.57, stateless is not a valid process class for coordinators",
				),
			),
			Entry("using invalid version for sharded rocksdb",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineShardedRocksDB,
						},
					},
				},
				fmt.Errorf("storage engine ssd-sharded-rocksdb is not supported on version 7.1.57"),
			),
			Entry("using valid version for sharded rocksdb",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.SupportsShardedRocksDB.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineShardedRocksDB,
						},
					},
				},
				nil,
			),
			Entry("using an unsupported FDB version",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.IncompatibleVersion.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
					},
				},
				fmt.Errorf("version: 7.0.0 is not supported, minimum supported version is: 7.1.0"),
			),
		)

		DescribeTable("it should validate AllowedPodModifications against pod templates",
			func(cluster *FoundationDBCluster, mods *AllowedPodModifications, expected error) {
				if expected == nil {
					Expect(cluster.Validate(mods)).NotTo(HaveOccurred())
					return
				}
				Expect(cluster.Validate(mods)).To(Equal(expected))
			},
			Entry("valid cluster, nil modifications",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
					},
				},
				nil,
				nil,
			),
			Entry("valid cluster, no pod template defined",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
					},
				},
				&AllowedPodModifications{AllowHostNetwork: new(false)},
				nil,
			),
			Entry(
				"forbidden hostNetwork in storage pod template",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{HostNetwork: true},
								},
							},
						},
					},
				},
				&AllowedPodModifications{AllowHostNetwork: new(false)},
				fmt.Errorf(
					"Forbidden PodSpec for storage: spec.HostNetwork is set to true, which is forbidden",
				),
			),
			Entry("allowed hostNetwork in storage pod template",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{HostNetwork: true},
								},
							},
						},
					},
				},
				&AllowedPodModifications{AllowHostNetwork: new(true)},
				nil,
			),
			Entry(
				"forbidden serviceAccountName in pod template",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{ServiceAccountName: "operator-sa"},
								},
							},
						},
					},
				},
				&AllowedPodModifications{
					AllowedServiceAccountNames: map[string]None{"other-sa": {}},
				},
				fmt.Errorf(
					"Forbidden PodSpec for storage: spec.ServiceAccountName is set to operator-sa, which is forbidden, allowed values: other-sa",
				),
			),
			Entry("allowed serviceAccountName in pod template",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{ServiceAccountName: "my-sa"},
								},
							},
						},
					},
				},
				&AllowedPodModifications{AllowedServiceAccountNames: map[string]None{"my-sa": {}}},
				nil,
			),
			Entry(
				"forbidden volume source in pod template",
				&FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{
										Volumes: []corev1.Volume{{
											Name: "credentials",
											VolumeSource: corev1.VolumeSource{
												Secret: &corev1.SecretVolumeSource{
													SecretName: "my-secret",
												},
											},
										}},
									},
								},
							},
						},
					},
				},
				&AllowedPodModifications{
					AllowedAdditionalVolumeSources: map[string]None{"configmap": {}},
				},
				fmt.Errorf(
					"Forbidden PodSpec for storage: spec.Volumes has a secret volume, which is forbidden, allowed volume types: configmap",
				),
			),
		)

		When("multiple process classes have forbidden pod specs", func() {
			It("should collect all violations into one error", func() {
				cluster := &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Version: Versions.Default.String(),
						DatabaseConfiguration: DatabaseConfiguration{
							StorageEngine: StorageEngineSSD2,
						},
						Processes: map[ProcessClass]ProcessSettings{
							ProcessClassStorage: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{HostNetwork: true},
								},
							},
							ProcessClassLog: {
								PodTemplate: &corev1.PodTemplateSpec{
									Spec: corev1.PodSpec{HostNetwork: true},
								},
							},
						},
					},
				}
				mods := &AllowedPodModifications{AllowHostNetwork: new(false)}
				err := cluster.Validate(mods)
				Expect(err).To(HaveOccurred())
				Expect(
					err,
				).To(MatchError(ContainSubstring("Forbidden PodSpec for storage: spec.HostNetwork is set to true, which is forbidden")))
				Expect(
					err,
				).To(MatchError(ContainSubstring("Forbidden PodSpec for log: spec.HostNetwork is set to true, which is forbidden")))
			})
		})
	})

	When("validating the monitor version of a cluster", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Version: "7.4.6",
					DatabaseConfiguration: DatabaseConfiguration{
						StorageEngine: StorageEngineSSD2,
					},
				},
			}
		})

		It("should not pin the main container image if the monitor version is unset", func() {
			Expect(cluster.UsePinnedMainContainerImage()).To(BeFalse())
			Expect(cluster.GetMonitorVersion()).To(BeEmpty())
			Expect(cluster.Validate(nil)).To(Succeed())
		})

		It("should not support the shared binary config", func() {
			Expect(cluster.MonitorSupportsSharedBinaryConfig()).To(BeFalse())
		})

		It("should default the monitor version to the version", func() {
			Expect(cluster.GetMonitorVersionOrDefault()).To(Equal("7.4.6"))
		})

		When("the monitor version is set", func() {
			BeforeEach(func() {
				cluster.Spec.MainContainer.MonitorVersion = new("7.3.63")
			})

			It("should not support the shared binary config for an old monitor version", func() {
				Expect(cluster.MonitorSupportsSharedBinaryConfig()).To(BeFalse())
			})

			When("the monitor version supports the shared binary config", func() {
				BeforeEach(func() {
					cluster.Spec.MainContainer.MonitorVersion = new("7.4.11")
				})

				It("should support the shared binary config", func() {
					Expect(cluster.MonitorSupportsSharedBinaryConfig()).To(BeTrue())
				})

				When("the image type is split", func() {
					BeforeEach(func() {
						cluster.Spec.ImageType = new(ImageTypeSplit)
					})

					It("should not support the shared binary config", func() {
						Expect(cluster.MonitorSupportsSharedBinaryConfig()).To(BeFalse())
					})
				})

				DescribeTable("when the disable annotation is set",
					func(value string, expected bool) {
						cluster.Annotations = map[string]string{
							DisableSharedBinaryConfigAnnotation: value,
						}
						Expect(cluster.MonitorSupportsSharedBinaryConfig()).To(Equal(expected))
					},
					Entry("true", "true", false),
					Entry("True", "True", false),
					Entry("1", "1", false),
					Entry("false", "false", true),
					Entry("empty", "", true),
					Entry("invalid", "disabled", true),
				)
			})

			It("should pin the main container image", func() {
				Expect(cluster.UsePinnedMainContainerImage()).To(BeTrue())
				Expect(cluster.GetMonitorVersion()).To(Equal("7.3.63"))
				Expect(cluster.GetMonitorVersionOrDefault()).To(Equal("7.3.63"))
				Expect(cluster.Validate(nil)).To(Succeed())
			})

			When("the monitor version is equal to the version", func() {
				BeforeEach(func() {
					cluster.Spec.Version = "7.3.63"
				})

				It("should be valid", func() {
					Expect(cluster.Validate(nil)).To(Succeed())
				})
			})

			When("the version is a different patch version of the monitor version", func() {
				BeforeEach(func() {
					cluster.Spec.Version = "7.3.64"
				})

				It("should be valid", func() {
					Expect(cluster.Validate(nil)).To(Succeed())
				})
			})

			When("the monitor version is invalid", func() {
				BeforeEach(func() {
					cluster.Spec.MainContainer.MonitorVersion = new("invalid")
				})

				It("should return an error", func() {
					Expect(
						cluster.Validate(nil),
					).To(MatchError(ContainSubstring("monitorVersion is not a valid version")))
				})
			})

			When("the image type is split", func() {
				BeforeEach(func() {
					cluster.Spec.ImageType = new(ImageTypeSplit)
				})

				It("should return an error", func() {
					Expect(
						cluster.Validate(nil),
					).To(MatchError(ContainSubstring("only supported with the unified image type")))
					Expect(cluster.UsePinnedMainContainerImage()).To(BeFalse())
				})
			})

			When("the monitor version is set on the sidecar container", func() {
				BeforeEach(func() {
					cluster.Spec.SidecarContainer.MonitorVersion = new("7.3.63")
				})

				It("should return an error", func() {
					Expect(
						cluster.Validate(nil),
					).To(MatchError(ContainSubstring("not supported for the sidecar container")))
				})
			})

			When("a patch upgrade is in progress", func() {
				BeforeEach(func() {
					cluster.Status.RunningVersion = "7.4.5"
				})

				It("should be valid", func() {
					Expect(cluster.Validate(nil)).To(Succeed())
				})
			})

			When("an upgrade to a protocol incompatible version is in progress", func() {
				BeforeEach(func() {
					cluster.Status.RunningVersion = "7.3.63"
				})

				It("should be valid", func() {
					Expect(cluster.Validate(nil)).To(Succeed())
				})
			})
		})
	})

	When("adding processes to the no-schedule list", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{}
		})

		When("the no-schedule list is empty", func() {
			type testCase struct {
				Instances                     []ProcessGroupID
				ExpectedInstancesInNoSchedule []ProcessGroupID
			}

			DescribeTable("should add all targeted processes to the no-schedule list",
				func(tc testCase) {
					cluster.AddProcessGroupsToNoScheduleList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.NoSchedule,
					).To(ContainElements(tc.ExpectedInstancesInNoSchedule))
					Expect(
						len(cluster.Spec.Buggify.NoSchedule),
					).To(Equal(len(tc.ExpectedInstancesInNoSchedule)))
				},
				Entry("Adding single instance",
					testCase{
						Instances:                     []ProcessGroupID{"instance-1"},
						ExpectedInstancesInNoSchedule: []ProcessGroupID{"instance-1"},
					}),
				Entry("Adding multiple instances",
					testCase{
						Instances:                     []ProcessGroupID{"instance-1", "instance-2"},
						ExpectedInstancesInNoSchedule: []ProcessGroupID{"instance-1", "instance-2"},
					}),
			)
		})

		When("the no-schedule list is not empty", func() {
			BeforeEach(func() {
				cluster.Spec.Buggify.NoSchedule = []ProcessGroupID{"instance-1"}
			})

			type testCase struct {
				Instances                     []ProcessGroupID
				ExpectedInstancesInNoSchedule []ProcessGroupID
			}

			DescribeTable("should add all targeted processes to no-schedule list",
				func(tc testCase) {
					cluster.AddProcessGroupsToNoScheduleList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.NoSchedule,
					).To(ContainElements(tc.ExpectedInstancesInNoSchedule))
					Expect(
						len(cluster.Spec.Buggify.NoSchedule),
					).To(Equal(len(tc.ExpectedInstancesInNoSchedule)))
				},
				Entry("Adding single instance",
					testCase{
						Instances:                     []ProcessGroupID{"instance-2"},
						ExpectedInstancesInNoSchedule: []ProcessGroupID{"instance-1", "instance-2"},
					}),
				Entry("Adding multiple instances",
					testCase{
						Instances: []ProcessGroupID{"instance-2", "instance-3"},
						ExpectedInstancesInNoSchedule: []ProcessGroupID{
							"instance-1",
							"instance-2",
							"instance-3",
						},
					}),
			)
		})

	})

	When("removing processes from the no-schedule list", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Buggify: BuggifyConfig{
						NoSchedule: []ProcessGroupID{"instance-1", "instance-2", "instance-3"},
					},
				},
			}
		})

		type testCase struct {
			Instances                         []ProcessGroupID
			ExpectedInstancesInNoScheduleList []ProcessGroupID
		}

		DescribeTable("should remove all targeted processes from the no-schedule list",
			func(tc testCase) {
				cluster.RemoveProcessGroupsFromNoScheduleList(tc.Instances)
				Expect(
					cluster.Spec.Buggify.NoSchedule,
				).To(ContainElements(tc.ExpectedInstancesInNoScheduleList))
				Expect(
					len(cluster.Spec.Buggify.NoSchedule),
				).To(Equal(len(tc.ExpectedInstancesInNoScheduleList)))
			},
			Entry("Removing single instance",
				testCase{
					Instances:                         []ProcessGroupID{"instance-1"},
					ExpectedInstancesInNoScheduleList: []ProcessGroupID{"instance-2", "instance-3"},
				}),
			Entry("Removing multiple instances",
				testCase{
					Instances:                         []ProcessGroupID{"instance-2", "instance-3"},
					ExpectedInstancesInNoScheduleList: []ProcessGroupID{"instance-1"},
				}),
		)

	})

	When("adding processes to the crash-loop list", func() {
		var cluster *FoundationDBCluster

		BeforeEach(func() {
			cluster = &FoundationDBCluster{}
		})

		When("the crash-loop list is empty", func() {
			type testCase struct {
				Instances                    []ProcessGroupID
				ExpectedInstancesInCrashLoop []ProcessGroupID
			}

			DescribeTable("should add all targeted processes to the crash-loop list",
				func(tc testCase) {
					cluster.AddProcessGroupsToCrashLoopList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.CrashLoop,
					).To(ContainElements(tc.ExpectedInstancesInCrashLoop))
					Expect(
						len(cluster.Spec.Buggify.CrashLoop),
					).To(Equal(len(tc.ExpectedInstancesInCrashLoop)))
				},
				Entry("Adding single instance",
					testCase{
						Instances:                    []ProcessGroupID{"instance-1"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1"},
					}),
				Entry("Adding multiple instances",
					testCase{
						Instances:                    []ProcessGroupID{"instance-1", "instance-2"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1", "instance-2"},
					}),
				Entry("Adding all instances",
					testCase{
						Instances:                    []ProcessGroupID{"*"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"*"},
					}),
			)
		})

		When("the crash-loop list is not empty", func() {
			BeforeEach(func() {
				cluster.Spec.Buggify.CrashLoop = []ProcessGroupID{"instance-1"}
			})

			type testCase struct {
				Instances                    []ProcessGroupID
				ExpectedInstancesInCrashLoop []ProcessGroupID
			}

			DescribeTable("should add all targeted processes to crash-loop list",
				func(tc testCase) {
					cluster.AddProcessGroupsToCrashLoopList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.CrashLoop,
					).To(ContainElements(tc.ExpectedInstancesInCrashLoop))
					Expect(
						len(cluster.Spec.Buggify.CrashLoop),
					).To(Equal(len(tc.ExpectedInstancesInCrashLoop)))
				},
				Entry("Adding single instance",
					testCase{
						Instances:                    []ProcessGroupID{"instance-2"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1", "instance-2"},
					}),
				Entry("Adding multiple instances",
					testCase{
						Instances: []ProcessGroupID{"instance-2", "instance-3"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{
							"instance-1",
							"instance-2",
							"instance-3",
						},
					}),
				Entry("Adding all instances",
					testCase{
						Instances:                    []ProcessGroupID{"*"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1", "*"},
					}),
			)
		})

		When("the crash-loop list contains *", func() {
			BeforeEach(func() {
				cluster.Spec.Buggify.CrashLoop = []ProcessGroupID{"*"}
			})

			type testCase struct {
				Instances                    []ProcessGroupID
				ExpectedInstancesInCrashLoop []ProcessGroupID
			}

			DescribeTable("should add all targeted processes to crash-loop list",
				func(tc testCase) {
					cluster.AddProcessGroupsToCrashLoopList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.CrashLoop,
					).To(ContainElements(tc.ExpectedInstancesInCrashLoop))
					Expect(
						len(cluster.Spec.Buggify.CrashLoop),
					).To(Equal(len(tc.ExpectedInstancesInCrashLoop)))
				},
				Entry("Adding single instance",
					testCase{
						Instances:                    []ProcessGroupID{"instance-1"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1", "*"},
					}),
				Entry("Adding multiple instances",
					testCase{
						Instances: []ProcessGroupID{"instance-2", "instance-3"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{
							"*",
							"instance-2",
							"instance-3",
						},
					}),
				Entry("Adding all instances",
					testCase{
						Instances:                    []ProcessGroupID{"*"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"*"},
					}),
			)
		})

	})

	When("removing processes from the crash-loop list", func() {
		var cluster *FoundationDBCluster

		When("the crash-loop list does not contain *", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Buggify: BuggifyConfig{
							CrashLoop: []ProcessGroupID{"instance-1", "instance-2", "instance-3"},
						},
					},
				}
			})

			type testCase struct {
				Instances                    []ProcessGroupID
				ExpectedInstancesInCrashLoop []ProcessGroupID
			}

			DescribeTable("should remove all targeted processes from the crash-loop list",
				func(tc testCase) {
					cluster.RemoveProcessGroupsFromCrashLoopList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.CrashLoop,
					).To(ContainElements(tc.ExpectedInstancesInCrashLoop))
					Expect(
						len(cluster.Spec.Buggify.CrashLoop),
					).To(Equal(len(tc.ExpectedInstancesInCrashLoop)))
				},
				Entry("Removing single instance",
					testCase{
						Instances:                    []ProcessGroupID{"instance-1"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-2", "instance-3"},
					}),
				Entry("Removing multiple instances",
					testCase{
						Instances:                    []ProcessGroupID{"instance-2", "instance-3"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"instance-1"},
					}),
			)
		})

		When("the crash-loop list contain *", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						Buggify: BuggifyConfig{
							CrashLoop: []ProcessGroupID{
								"*",
								"instance-1",
								"instance-2",
								"instance-3",
							},
						},
					},
				}
			})

			type testCase struct {
				Instances                    []ProcessGroupID
				ExpectedInstancesInCrashLoop []ProcessGroupID
			}

			DescribeTable("should remove all targeted processes from the crash-loop list",
				func(tc testCase) {
					cluster.RemoveProcessGroupsFromCrashLoopList(tc.Instances)
					Expect(
						cluster.Spec.Buggify.CrashLoop,
					).To(ContainElements(tc.ExpectedInstancesInCrashLoop))
					Expect(
						len(cluster.Spec.Buggify.CrashLoop),
					).To(Equal(len(tc.ExpectedInstancesInCrashLoop)))
				},
				Entry("Removing single instance",
					testCase{
						Instances: []ProcessGroupID{"instance-1"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{
							"*",
							"instance-2",
							"instance-3",
						},
					}),
				Entry("Removing multiple instances",
					testCase{
						Instances:                    []ProcessGroupID{"instance-2", "instance-3"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{"*", "instance-1"},
					}),
				Entry("Removing *",
					testCase{
						Instances: []ProcessGroupID{"*"},
						ExpectedInstancesInCrashLoop: []ProcessGroupID{
							"instance-1",
							"instance-2",
							"instance-3",
						},
					}),
			)
		})
	})

	DescribeTable(
		"when checking if the cluster is being upgraded",
		func(cluster *FoundationDBCluster, isUpgraded bool, isCompatibleUpgrade bool) {
			Expect(cluster.IsBeingUpgraded()).To(Equal(isUpgraded))

			if !isUpgraded {
				return
			}

			Expect(cluster.VersionCompatibleUpgradeInProgress()).To(Equal(isCompatibleUpgrade))
			Expect(
				cluster.IsBeingUpgradedWithVersionIncompatibleVersion(),
			).To(Equal(!isCompatibleUpgrade))
		},
		Entry("no upgrade in progress",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Version: "7.1.27",
				},
				Status: FoundationDBClusterStatus{
					RunningVersion: "7.1.27",
				},
			}, false, false),
		Entry("patch upgrade",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Version: "7.1.29",
				},
				Status: FoundationDBClusterStatus{
					RunningVersion: "7.1.27",
				},
			}, true, true),
		Entry("minor upgrade",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Version: "7.2.3",
				},
				Status: FoundationDBClusterStatus{
					RunningVersion: "7.1.27",
				},
			}, true, false),
		Entry("major upgrade",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					Version: "8.0.0",
				},
				Status: FoundationDBClusterStatus{
					RunningVersion: "7.1.27",
				},
			}, true, false),
	)

	DescribeTable(
		"when getting the Pod name for a Process group",
		func(cluster *FoundationDBCluster, processGroup *ProcessGroupStatus, expected string) {
			Expect(processGroup.GetPodName(cluster)).To(Equal(expected))
		},
		Entry("when the process group has no prefix",
			&FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name: "testing-cluster",
				},
			},
			&ProcessGroupStatus{
				ProcessGroupID: "storage-1",
				ProcessClass:   ProcessClassStorage,
			},
			"testing-cluster-storage-1"),
		Entry("when the process group has a prefix",
			&FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name: "testing-cluster",
				},
			},
			&ProcessGroupStatus{
				ProcessGroupID: "this-is-my-fancy-prefix-storage-1",
				ProcessClass:   ProcessClassStorage,
			},
			"testing-cluster-storage-1"),
		Entry("when the process group has no prefix and the process class has an underscore",
			&FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name: "testing-cluster",
				},
			},
			&ProcessGroupStatus{
				ProcessGroupID: "cluster-controller-1",
				ProcessClass:   ProcessClassClusterController,
			},
			"testing-cluster-cluster-controller-1"),
		Entry("when the process group has a prefix and the process class has an underscore",
			&FoundationDBCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name: "testing-cluster",
				},
			},
			&ProcessGroupStatus{
				ProcessGroupID: "this-is-my-fancy-prefix-cluster-controller-1",
				ProcessClass:   ProcessClassClusterController,
			},
			"testing-cluster-cluster-controller-1"),
	)

	DescribeTable(
		"when adding a condition to a process group",
		func(processGroup *ProcessGroupStatus, condition ProcessGroupConditionType, expectedConditions []*ProcessGroupCondition) {
			processGroup.addCondition(condition)

			Expect(processGroup.ProcessGroupConditions).To(HaveLen(len(expectedConditions)))
			for _, expectedCondition := range expectedConditions {
				timestamp := processGroup.GetConditionTime(
					expectedCondition.ProcessGroupConditionType,
				)
				Expect(timestamp).NotTo(BeNil())
				if expectedCondition.Timestamp > 0 {
					Expect(*timestamp).To(BeNumerically("==", expectedCondition.Timestamp))
				}
			}
		},
		Entry("no conditions are present",
			&ProcessGroupStatus{},
			PodPending,
			[]*ProcessGroupCondition{
				{
					ProcessGroupConditionType: PodPending,
				},
			}),
		Entry("adding a duplicate condition",
			&ProcessGroupStatus{
				ProcessGroupConditions: []*ProcessGroupCondition{
					{
						ProcessGroupConditionType: PodPending,
						Timestamp:                 15,
					},
				},
			},
			PodPending,
			[]*ProcessGroupCondition{
				{
					ProcessGroupConditionType: PodPending,
					Timestamp:                 15,
				},
			}),
		Entry("adding a new condition",
			&ProcessGroupStatus{
				ProcessGroupConditions: []*ProcessGroupCondition{
					{
						ProcessGroupConditionType: PodPending,
					},
				},
			},
			PodFailing,
			[]*ProcessGroupCondition{
				{
					ProcessGroupConditionType: PodPending,
				},
				{
					ProcessGroupConditionType: PodFailing,
				},
			}),
		Entry(
			"adding the resource terminating condition to process group marked as removed and excluded",
			&ProcessGroupStatus{
				RemovalTimestamp: &metav1.Time{
					Time: time.Now(),
				},
				ExclusionSkipped: true,
			},
			ResourcesTerminating,
			[]*ProcessGroupCondition{
				{
					ProcessGroupConditionType: ResourcesTerminating,
				},
			},
		),
		Entry("adding another condition to process group marked as removed and excluded",
			&ProcessGroupStatus{
				RemovalTimestamp: &metav1.Time{
					Time: time.Now(),
				},
				ExclusionSkipped: true,
			},
			PodPending,
			[]*ProcessGroupCondition{}),
	)

	DescribeTable(
		"when marking a process group as excluded",
		func(processGroup *ProcessGroupStatus) {
			processGroup.SetExclude()

			Expect(processGroup.ProcessGroupConditions).To(HaveLen(0))
			Expect(processGroup.ExclusionTimestamp.IsZero()).To(BeFalse())
		},
		Entry("no conditions are present",
			&ProcessGroupStatus{}),
		Entry("one condition is present",
			&ProcessGroupStatus{
				ProcessGroupConditions: []*ProcessGroupCondition{
					{
						ProcessGroupConditionType: PodPending,
					},
				},
			}),
		Entry("multiple conditions are present",
			&ProcessGroupStatus{
				ProcessGroupConditions: []*ProcessGroupCondition{
					{
						ProcessGroupConditionType: PodPending,
					},
					{
						ProcessGroupConditionType: PodFailing,
					},
				},
			}),
	)

	When("getting the ID number from the process group ID", func() {
		Context("with a storage ID", func() {
			It("can parse the ID", func() {
				id, err := ProcessGroupID("storage-12").GetIDNumber()
				Expect(err).NotTo(HaveOccurred())
				Expect(id).To(Equal(12))
			})
		})

		Context("with a cluster controller ID", func() {
			It("can parse the ID", func() {
				id, err := ProcessGroupID("cluster_controller-3").GetIDNumber()
				Expect(err).NotTo(HaveOccurred())
				Expect(id).To(Equal(3))
			})
		})

		Context("with a custom prefix", func() {
			It("parses the prefix", func() {
				id, err := ProcessGroupID("dc1-storage-12").GetIDNumber()
				Expect(err).NotTo(HaveOccurred())
				Expect(id).To(Equal(12))
			})
		})

		Context("with no prefix", func() {
			It("gives a parsing error", func() {
				_, err := ProcessGroupID("6").GetIDNumber()
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(Equal("could not parse process group ID 6"))
			})
		})

		Context("with no numbers", func() {
			It("gives a parsing error", func() {
				_, err := ProcessGroupID("storage").GetIDNumber()
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(Equal("could not parse process group ID storage"))
			})
		})

		Context("with a text suffix", func() {
			It("gives a parsing error", func() {
				_, err := ProcessGroupID("storage-bad").GetIDNumber()
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(Equal("could not parse process group ID storage-bad"))
			})
		})
	})

	DescribeTable(
		"getting the process class from the process group ID",
		func(input ProcessGroupID, expected ProcessClass) {
			Expect(input.GetProcessClass()).To(Equal(expected))
		},
		Entry("storage ID",
			ProcessGroupID("storage-12"),
			ProcessClassStorage,
		),
		Entry("cluster controller ID",
			ProcessGroupID("cluster_controller-12"),
			ProcessClassClusterController,
		),
		Entry("with a custom prefix",
			ProcessGroupID("dc1-storage-12"),
			ProcessClassStorage,
		),
	)

	DescribeTable(
		"when checking if all addresses are excluded for a process group",
		func(processGroupStatus *ProcessGroupStatus, remainingMap map[string]bool, expected bool, expectedErr error) {
			excluded, err := processGroupStatus.AllAddressesExcluded(log, remainingMap)
			Expect(excluded).To(Equal(expected))

			if expectedErr != nil {
				Expect(err).To(HaveOccurred())
				Expect(err).To(Equal(expectedErr))
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		},
		Entry(
			"process group has no addresses",
			&ProcessGroupStatus{},
			nil,
			false,
			fmt.Errorf(
				"process has no addresses, cannot safely determine if process can be removed",
			),
		),
		Entry("process group is excluded",
			&ProcessGroupStatus{
				ExclusionSkipped: true,
			},
			nil,
			true,
			nil,
		),
		Entry("process group is excluded",
			&ProcessGroupStatus{
				ExclusionTimestamp: &metav1.Time{Time: time.Now()},
			},
			nil,
			true,
			nil,
		),
		Entry("process group has single addresses missing in remaining",
			&ProcessGroupStatus{
				Addresses: []string{
					"192.168.0.1",
				},
			},
			nil,
			false,
			fmt.Errorf("process has missing address in exclusion results: 192.168.0.1"),
		),
		Entry("process group has single addresses present in remaining as not excluded",
			&ProcessGroupStatus{
				Addresses: []string{
					"192.168.0.1",
				},
			},
			map[string]bool{
				"192.168.0.1": true,
			},
			false,
			fmt.Errorf("process has missing address in exclusion results: 192.168.0.1"),
		),
		Entry("process group has single addresses present in remaining as excluded",
			&ProcessGroupStatus{
				Addresses: []string{
					"192.168.0.1",
				},
			},
			map[string]bool{
				"192.168.0.1": false,
			},
			true,
			nil,
		),
		Entry("process group has two addresses and only one is present in remaining as excluded",
			&ProcessGroupStatus{
				Addresses: []string{
					"192.168.0.1",
					"192.168.0.2",
				},
			},
			map[string]bool{
				"192.168.0.1": false,
			},
			false,
			fmt.Errorf("process has missing address in exclusion results: 192.168.0.2"),
		),
		Entry("process group has two addresses and both are present in remaining as excluded",
			&ProcessGroupStatus{
				Addresses: []string{
					"192.168.0.1",
					"192.168.0.2",
				},
			},
			map[string]bool{
				"192.168.0.1": false,
				"192.168.0.2": true,
			},
			false,
			fmt.Errorf("process has missing address in exclusion results: 192.168.0.2"),
		),
		Entry(
			"process group is excluded using locality and it is present in the remaining map as excluded",
			&ProcessGroupStatus{
				ProcessGroupID: "storage-1",
			},
			map[string]bool{
				fmt.Sprintf("%s:storage-1", FDBLocalityExclusionPrefix): false,
			},
			true,
			nil,
		),
		Entry(
			"process group is excluded using locality and it is present in the remaining map as not excluded",
			&ProcessGroupStatus{
				ProcessGroupID: "storage-1",
			},
			map[string]bool{
				fmt.Sprintf("%s:storage-1", FDBLocalityExclusionPrefix): true,
			},
			false,
			fmt.Errorf(
				"process has missing exclusion string in exclusion results: %s",
				fmt.Sprintf("%s:storage-1", FDBLocalityExclusionPrefix),
			),
		),
	)

	DescribeTable(
		"when getting the removal mode",
		func(cluster *FoundationDBCluster, expected PodUpdateMode) {
			Expect(cluster.GetRemovalMode()).To(Equal(expected))
		},
		Entry("no removal mode defined",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					AutomationOptions: FoundationDBClusterAutomationOptions{
						DeletionMode: PodUpdateModeAll,
					},
				},
			}, PodUpdateModeZone),
		Entry("removal mode zone defined",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					AutomationOptions: FoundationDBClusterAutomationOptions{
						DeletionMode: PodUpdateModeAll,
						RemovalMode:  PodUpdateModeZone,
					},
				},
			}, PodUpdateModeZone),
		Entry("removal mode none defined",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					AutomationOptions: FoundationDBClusterAutomationOptions{
						DeletionMode: PodUpdateModeAll,
						RemovalMode:  PodUpdateModeNone,
					},
				},
			}, PodUpdateModeNone),
	)

	DescribeTable("when getting the lock ID", func(cluster *FoundationDBCluster, expected string) {
		Expect(cluster.GetLockID()).To(Equal(expected))
	},
		Entry("no ProcessGroupIDPrefix is defined",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{},
			}, ""),
		Entry("ProcessGroupIDPrefix is defined",
			&FoundationDBCluster{
				Spec: FoundationDBClusterSpec{
					ProcessGroupIDPrefix: "testing",
				},
			}, "testing"),
	)

	When("creating a new ProcessGroup", func() {
		var processGroupID ProcessGroupID
		var processClass ProcessClass
		var processGroup *ProcessGroupStatus

		JustBeforeEach(func() {
			processGroup = NewProcessGroupStatus(processGroupID, processClass, nil)
		})

		When("the ProcessGroup is stateful", func() {
			BeforeEach(func() {
				processGroupID = "storage-1"
				processClass = ProcessClassStorage
			})

			It("should create the new ProcessGroup with the initial conditions", func() {
				Expect(processGroup).NotTo(BeNil())
				Expect(processGroup.ProcessGroupConditions).To(HaveLen(3))
				Expect(processGroup.ProcessClass).To(Equal(processClass))
				Expect(processGroup.ProcessGroupID).To(Equal(processGroupID))
			})
		})

		When("the ProcessGroup is stateless", func() {
			BeforeEach(func() {
				processGroupID = "stateless-1"
				processClass = ProcessClassStateless
			})

			It("should create the new ProcessGroup with the initial conditions", func() {
				Expect(processGroup).NotTo(BeNil())
				Expect(processGroup.ProcessGroupConditions).To(HaveLen(2))
				Expect(processGroup.ProcessClass).To(Equal(processClass))
				Expect(processGroup.ProcessGroupID).To(Equal(processGroupID))
			})
		})
	})

	When("validating if the new process group ID is allowed", func() {
		var valid bool
		var cluster *FoundationDBCluster
		var exclusions map[ProcessGroupID]None

		JustBeforeEach(func() {
			valid = cluster.newProcessGroupIDAllowed(ProcessGroupID("storage-1"), exclusions)
		})

		When("no process group is marked for removal or excluded", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{}
			})

			It("should detect the new process group ID as valid", func() {
				Expect(valid).To(BeTrue())
			})
		})

		When("the process group is marked for removal", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{
					Spec: FoundationDBClusterSpec{
						ProcessGroupsToRemove: []ProcessGroupID{ProcessGroupID("storage-1")},
					},
				}
			})

			It("should detect the new process group ID as invalid", func() {
				Expect(valid).To(BeFalse())
			})
		})

		When("the process group is excluded", func() {
			BeforeEach(func() {
				cluster = &FoundationDBCluster{}
				exclusions = map[ProcessGroupID]None{
					ProcessGroupID("storage-1"): {},
				}
			})

			It("should detect the new process group ID as invalid", func() {
				Expect(valid).To(BeFalse())
			})
		})
	})
})
