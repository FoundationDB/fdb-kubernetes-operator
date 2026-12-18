/*
 * remove_test.go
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

package removals

import (
	"errors"
	"fmt"
	"net"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/pkg/fdbadminclient"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("remove", func() {
	When("getting the zoned removals", func() {
		It("should return the correct mapping", func() {
			zones, timestamp, err := GetZonedRemovals([]*fdbv1beta2.ProcessGroupStatus{
				{
					ProcessGroupID: "1",
					FaultDomain:    "zone1",
				},
				{
					ProcessGroupID: "2",
					FaultDomain:    "zone1",
				},
				{
					ProcessGroupID: "3",
					FaultDomain:    "zone3",
				},
				{
					ProcessGroupID: "4",
				},
				{
					ProcessGroupID: "5",
					FaultDomain:    "zone5",
					ProcessGroupConditions: []*fdbv1beta2.ProcessGroupCondition{
						{
							ProcessGroupConditionType: fdbv1beta2.ResourcesTerminating,
							Timestamp:                 1,
						},
					},
				},
				{
					ProcessGroupID: "6",
					FaultDomain:    "zone6",
					ProcessGroupConditions: []*fdbv1beta2.ProcessGroupCondition{
						{
							ProcessGroupConditionType: fdbv1beta2.ResourcesTerminating,
							Timestamp:                 42,
						},
					},
				},
			})

			Expect(err).NotTo(HaveOccurred())
			Expect(len(zones)).To(BeNumerically("==", 4))

			Expect(len(zones["zone1"])).To(BeNumerically("==", 2))
			Expect(zones["zone1"]).To(ConsistOf(
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "1",
					FaultDomain:    "zone1",
				},
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "2",
					FaultDomain:    "zone1",
				}))

			Expect(len(zones["zone3"])).To(BeNumerically("==", 1))
			Expect(zones["zone3"]).To(ConsistOf(
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "3",
					FaultDomain:    "zone3",
				},
			))

			Expect(len(zones[UnknownZone])).To(BeNumerically("==", 1))
			Expect(zones[UnknownZone]).To(ConsistOf(
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "4",
					FaultDomain:    "",
				},
			))

			Expect(len(zones[TerminatingZone])).To(BeNumerically("==", 2))
			Expect(zones[TerminatingZone]).To(ConsistOf(
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "5",
					FaultDomain:    "zone5",
					ProcessGroupConditions: []*fdbv1beta2.ProcessGroupCondition{
						{
							ProcessGroupConditionType: fdbv1beta2.ResourcesTerminating,
							Timestamp:                 1,
						},
					},
				},
				&fdbv1beta2.ProcessGroupStatus{
					ProcessGroupID: "6",
					FaultDomain:    "zone6",
					ProcessGroupConditions: []*fdbv1beta2.ProcessGroupCondition{
						{
							ProcessGroupConditionType: fdbv1beta2.ResourcesTerminating,
							Timestamp:                 42,
						},
					},
				},
			))

			Expect(timestamp).To(BeNumerically("==", 42))
		})
	})

	When("getting the process groups to remove", func() {
		zones := map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus{
			"zone1": {
				{
					ProcessGroupID: "1",
					FaultDomain:    "zone1",
				},
				{
					ProcessGroupID: "2",
					FaultDomain:    "zone1",
				},
			},
			"zone3": {
				{
					ProcessGroupID: "3",
					FaultDomain:    "zone3",
				},
				{
					ProcessGroupID: "4",
					FaultDomain:    "zone3",
				},
			},
			UnknownZone: {
				{
					ProcessGroupID: "5",
					FaultDomain:    UnknownZone,
				},
			},
		}

		DescribeTable(
			"should delete the Pods based on the deletion mode",
			func(removalMode fdbv1beta2.PodUpdateMode, zones map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus, expected int, expectedErr error) {
				_, removals, err := GetProcessGroupsToRemove(removalMode, zones)
				if expectedErr != nil {
					Expect(err).To(Equal(expectedErr))
				}

				Expect(len(removals)).To(Equal(expected))
			},
			Entry("With the deletion mode Zone",
				fdbv1beta2.PodUpdateModeZone,
				zones,
				2,
				nil),
			Entry("With the deletion mode Zone and only terminating process groups",
				fdbv1beta2.PodUpdateModeZone,
				map[fdbv1beta2.FaultDomain][]*fdbv1beta2.ProcessGroupStatus{
					TerminatingZone: {
						{
							ProcessGroupID: "1",
							FaultDomain:    "zone1",
						},
						{
							ProcessGroupID: "2",
							FaultDomain:    "zone1",
						},
					},
				},
				0,
				nil),
			Entry("With the deletion mode Process Group",
				fdbv1beta2.PodUpdateModeProcessGroup,
				zones,
				1,
				nil),
			Entry("With the deletion mode All",
				fdbv1beta2.PodUpdateModeAll,
				zones,
				5,
				nil),
			Entry("With the deletion mode None",
				fdbv1beta2.PodUpdateModeNone,
				zones,
				0,
				nil),
			Entry("With an invalid deletion mode",
				fdbv1beta2.PodUpdateMode("banana"),
				zones,
				0,
				fmt.Errorf("unknown deletion mode: \"banana\"")),
		)
	})

	When("checking if a removal is allowed", func() {
		DescribeTable(
			"should return if a removal is allowed and the wait time",
			func(lastDeletion int64, currentTimestamp int64, waitBetween int, expectedRes bool, expectedWaitTime int64) {
				waitTime, ok := RemovalAllowed(lastDeletion, currentTimestamp, waitBetween)
				Expect(ok).To(Equal(expectedRes))
				Expect(waitTime).To(Equal(expectedWaitTime))
			},
			Entry("No last deletion",
				int64(0),
				int64(120),
				60,
				true,
				int64(0)),
			Entry("With a recent deletion",
				int64(120),
				int64(121),
				60,
				false,
				int64(59)),
			Entry("With a recent deletion",
				int64(120),
				int64(179),
				60,
				false,
				int64(1)),
			Entry("With a recent deletion but enough wait time",
				int64(120),
				int64(181),
				60,
				true,
				int64(0)),
			Entry("With a recent deletion but a short wait time",
				int64(120),
				int64(121),
				0,
				true,
				int64(0)),
			Entry("With a recent deletion and a long wait time",
				int64(120),
				int64(181),
				120,
				false,
				int64(59)),
		)
	})

	When("getting the remaining map with a recent recovery", func() {
		var cluster *fdbv1beta2.FoundationDBCluster
		var status *fdbv1beta2.FoundationDBStatus

		// The last recovery was 60 seconds ago, which is above the cap for stateless exclusions (30 seconds) but below
		// the configured minimum recovery time.
		const secondsSinceLastRecovery = 60.0
		const configuredMinimumRecoveryTime = 120.0

		BeforeEach(func() {
			cluster = &fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					RunningVersion: fdbv1beta2.Versions.Default.String(),
				},
			}
		})

		DescribeTable(
			"should only cap the minimum recovery time if all process groups to validate are stateless",
			func(processClasses []fdbv1beta2.ProcessClass, expectError bool) {
				for idx, processClass := range processClasses {
					cluster.Status.ProcessGroups = append(
						cluster.Status.ProcessGroups,
						&fdbv1beta2.ProcessGroupStatus{
							ProcessGroupID: fdbv1beta2.ProcessGroupID(
								fmt.Sprintf("%s-%d", processClass, idx),
							),
							ProcessClass:     processClass,
							Addresses:        []string{fmt.Sprintf("192.0.0.%d", idx+1)},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
					)
				}

				// Regenerate the status, as the process groups are added after the BeforeEach.
				status = statusForAllProcessGroups(cluster)
				status.Client.DatabaseStatus.Available = true
				status.Cluster.RecoveryState.SecondsSinceLastRecovered = secondsSinceLastRecovery

				_, err := GetRemainingMap(
					logr.Discard(),
					excludeFailingAdminClient{},
					cluster,
					status,
					configuredMinimumRecoveryTime,
				)
				if expectError {
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("last recovery was"))
				} else {
					Expect(err).NotTo(HaveOccurred())
				}
			},
			Entry("only a stateless process group",
				[]fdbv1beta2.ProcessClass{fdbv1beta2.ProcessClassStateless},
				false),
			Entry("multiple stateless process groups",
				[]fdbv1beta2.ProcessClass{
					fdbv1beta2.ProcessClassStateless,
					fdbv1beta2.ProcessClassCommitProxy,
				},
				false),
			Entry("one storage and one stateless process group",
				[]fdbv1beta2.ProcessClass{
					fdbv1beta2.ProcessClassStorage,
					fdbv1beta2.ProcessClassStateless,
				},
				true),
			Entry("only a storage process group",
				[]fdbv1beta2.ProcessClass{fdbv1beta2.ProcessClassStorage},
				true),
			Entry("a stateless and a general process group",
				[]fdbv1beta2.ProcessClass{
					fdbv1beta2.ProcessClassStateless,
					fdbv1beta2.ProcessClassGeneral,
				},
				true),
		)

		It(
			"should still block stateless process groups if the last recovery was within the cap",
			func() {
				cluster.Status.ProcessGroups = []*fdbv1beta2.ProcessGroupStatus{
					{
						ProcessGroupID:   "stateless-1",
						ProcessClass:     fdbv1beta2.ProcessClassStateless,
						Addresses:        []string{"192.0.0.1"},
						RemovalTimestamp: &metav1.Time{Time: time.Now()},
					},
				}
				status = statusForAllProcessGroups(cluster)
				status.Client.DatabaseStatus.Available = true
				status.Cluster.RecoveryState.SecondsSinceLastRecovered = MaxMinimumRecoveryTimeForStatelessExclusion - 1

				_, err := GetRemainingMap(
					logr.Discard(),
					excludeFailingAdminClient{},
					cluster,
					status,
					configuredMinimumRecoveryTime,
				)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("last recovery was"))
			},
		)
	})

	DescribeTable("when getting the minimum recovery time for stateless exclusions",
		func(configured float64, expected float64) {
			Expect(
				MinimumRecoveryTimeForStatelessExclusion(configured),
			).To(BeNumerically("==", expected))
		},
		Entry("with the default value", 120.0, 30.0),
		Entry("with a value equal to the cap", 30.0, 30.0),
		Entry("with a value below the cap", 10.0, 10.0),
		Entry("with a disabled check", 0.0, 0.0),
	)

	DescribeTable(
		"when getting the addresses to validate before removal",
		func(cluster *fdbv1beta2.FoundationDBCluster, expected []fdbv1beta2.ProcessAddress) {
			remainingMap, addresses, _ := getAddressesToValidateBeforeRemoval(
				logr.Discard(),
				cluster,
				statusForAllProcessGroups(cluster),
			)
			Expect(addresses).To(ConsistOf(expected))
			for _, address := range addresses {
				Expect(remainingMap).To(HaveKeyWithValue(address.String(), false))
			}
			Expect(remainingMap).To(HaveLen(len(expected)))
		},
		Entry("when no process groups must be removed",
			&fdbv1beta2.FoundationDBCluster{},
			nil,
		),
		Entry("when one storage process group must be removed",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			[]fdbv1beta2.ProcessAddress{
				{
					IPAddress: net.ParseIP("192.0.0.1"),
				},
			},
		),
		Entry("when one storage process group must be removed but is already excluded",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
							RemovalTimestamp:   &metav1.Time{Time: time.Now()},
							ExclusionTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			nil,
		),
		Entry("when one storage process group must be removed with locality based exclusions",
			&fdbv1beta2.FoundationDBCluster{
				Spec: fdbv1beta2.FoundationDBClusterSpec{
					AutomationOptions: fdbv1beta2.FoundationDBClusterAutomationOptions{
						UseLocalitiesForExclusion: new(true),
					},
				},
				Status: fdbv1beta2.FoundationDBClusterStatus{
					RunningVersion: fdbv1beta2.Versions.SupportsLocalityBasedExclusions.String(),
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			[]fdbv1beta2.ProcessAddress{
				{
					StringAddress: fdbv1beta2.FDBLocalityExclusionPrefix + ":" + "storage-1",
				},
			},
		),
		Entry("when one log process group must be removed",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			[]fdbv1beta2.ProcessAddress{
				{
					IPAddress: net.ParseIP("192.0.0.4"),
				},
			},
		),
		Entry("when one log process group must be removed but is already excluded",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},

							RemovalTimestamp:   &metav1.Time{Time: time.Now()},
							ExclusionTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			nil,
		),
		Entry("when one log process group must be removed with locality based exclusions",
			&fdbv1beta2.FoundationDBCluster{
				Spec: fdbv1beta2.FoundationDBClusterSpec{
					AutomationOptions: fdbv1beta2.FoundationDBClusterAutomationOptions{
						UseLocalitiesForExclusion: new(true),
					},
				},
				Status: fdbv1beta2.FoundationDBClusterStatus{
					RunningVersion: fdbv1beta2.Versions.SupportsLocalityBasedExclusions.String(),
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
						},
					},
				},
			},
			[]fdbv1beta2.ProcessAddress{
				{
					StringAddress: fdbv1beta2.FDBLocalityExclusionPrefix + ":" + "log-1",
				},
				{
					IPAddress: net.ParseIP("192.0.0.4"),
				},
			},
		),
		Entry("when one process group with multiple addresses must be removed",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
						{
							ProcessGroupID: "storage-3",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.3",
							},
						},
						{
							ProcessGroupID: "log-1",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.4",
							},
						},
						{
							ProcessGroupID: "log-2",
							ProcessClass:   fdbv1beta2.ProcessClassLog,
							Addresses: []string{
								"192.0.0.5",
								"192.0.0.6",
							},
							RemovalTimestamp: &metav1.Time{Time: time.Now()},
						},
					},
				},
			},
			[]fdbv1beta2.ProcessAddress{
				{
					IPAddress: net.ParseIP("192.0.0.5"),
				},
				{
					IPAddress: net.ParseIP("192.0.0.6"),
				},
			},
		),
	)

	DescribeTable(
		"when a process group flagged excluded is missing from machine-readable status",
		func(cluster *fdbv1beta2.FoundationDBCluster, missingProcessGroupID fdbv1beta2.ProcessGroupID, expected []fdbv1beta2.ProcessAddress) {
			status := statusForAllProcessGroups(cluster)
			delete(status.Cluster.Processes, missingProcessGroupID)
			_, addresses, _ := getAddressesToValidateBeforeRemoval(logr.Discard(), cluster, status)
			Expect(addresses).To(ConsistOf(expected))
		},
		Entry(
			"its addresses are forced into validation so the live exclude command can re-verify them",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
							RemovalTimestamp:   &metav1.Time{Time: time.Now()},
							ExclusionTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
					},
				},
			},
			fdbv1beta2.ProcessGroupID("storage-1"),
			[]fdbv1beta2.ProcessAddress{
				{
					IPAddress: net.ParseIP("192.0.0.1"),
				},
			},
		),
		Entry(
			"a flagged-excluded group still present in status is trusted and not re-validated",
			&fdbv1beta2.FoundationDBCluster{
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID: "storage-1",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.1",
							},
							RemovalTimestamp:   &metav1.Time{Time: time.Now()},
							ExclusionTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "storage-2",
							ProcessClass:   fdbv1beta2.ProcessClassStorage,
							Addresses: []string{
								"192.0.0.2",
							},
						},
					},
				},
			},
			fdbv1beta2.ProcessGroupID("storage-2"),
			nil,
		),
	)

	When("the IP address of a removed process group is reused by another process group", func() {
		var cluster *fdbv1beta2.FoundationDBCluster
		var status *fdbv1beta2.FoundationDBStatus

		BeforeEach(func() {
			cluster = &fdbv1beta2.FoundationDBCluster{
				Spec: fdbv1beta2.FoundationDBClusterSpec{
					Version: fdbv1beta2.Versions.Default.String(),
				},
				Status: fdbv1beta2.FoundationDBClusterStatus{
					ProcessGroups: []*fdbv1beta2.ProcessGroupStatus{
						{
							ProcessGroupID:     "log-1",
							ProcessClass:       fdbv1beta2.ProcessClassLog,
							Addresses:          []string{"192.0.0.1"},
							RemovalTimestamp:   &metav1.Time{Time: time.Now()},
							ExclusionTimestamp: &metav1.Time{Time: time.Now()},
						},
						{
							ProcessGroupID: "stateless-1",
							ProcessClass:   fdbv1beta2.ProcessClassStateless,
							Addresses:      []string{"192.0.0.1"},
						},
					},
				},
			}
			status = statusForAllProcessGroups(cluster)
			delete(status.Cluster.Processes, "log-1")
			stateless := status.Cluster.Processes["stateless-1"]
			stateless.Address = fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP("192.0.0.1")}
			status.Cluster.Processes["stateless-1"] = stateless
		})

		It("should only validate the locality of the process group", func() {
			_, addresses, _ := getAddressesToValidateBeforeRemoval(logr.Discard(), cluster, status)
			Expect(addresses).To(ConsistOf(
				fdbv1beta2.ProcessAddress{StringAddress: "locality_instance_id:log-1"},
			))
		})

		When("locality based exclusions are disabled", func() {
			BeforeEach(func() {
				cluster.Spec.AutomationOptions.UseLocalitiesForExclusion = new(false)
			})

			It("should still validate the address", func() {
				_, addresses, _ := getAddressesToValidateBeforeRemoval(
					logr.Discard(),
					cluster,
					status,
				)
				Expect(addresses).To(ConsistOf(
					fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP("192.0.0.1")},
				))
			})
		})

		When(
			"a process of the removed process group still reports with the same IP address",
			func() {
				BeforeEach(func() {
					// Without the exclusion timestamp the address is always validated.
					cluster.Status.ProcessGroups[0].ExclusionTimestamp = nil
					status.Cluster.Processes["log-1-2"] = fdbv1beta2.FoundationDBStatusProcessInfo{
						Address: fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP("192.0.0.1")},
						Locality: map[string]string{
							fdbv1beta2.FDBLocalityInstanceIDKey: "log-1",
						},
					}
				})

				It("should still validate the address", func() {
					_, addresses, _ := getAddressesToValidateBeforeRemoval(
						logr.Discard(),
						cluster,
						status,
					)
					Expect(addresses).To(ConsistOf(
						fdbv1beta2.ProcessAddress{StringAddress: "locality_instance_id:log-1"},
						fdbv1beta2.ProcessAddress{IPAddress: net.ParseIP("192.0.0.1")},
					))
				})
			},
		)
	})
})

// statusForAllProcessGroups builds a synthetic FoundationDBStatus that contains a process
// for every process group in the cluster, mirroring how the operator's update_status sees
// a fully-reporting cluster. Test entries can delete entries from the result to model a
// process going missing.
func statusForAllProcessGroups(
	cluster *fdbv1beta2.FoundationDBCluster,
) *fdbv1beta2.FoundationDBStatus {
	processes := map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{}
	for _, pg := range cluster.Status.ProcessGroups {
		processes[pg.ProcessGroupID] = fdbv1beta2.FoundationDBStatusProcessInfo{
			Locality: map[string]string{
				fdbv1beta2.FDBLocalityInstanceIDKey: string(pg.ProcessGroupID),
			},
		}
	}
	return &fdbv1beta2.FoundationDBStatus{
		Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
			Processes: processes,
		},
	}
}

// excludeFailingAdminClient is an admin client that fails every exclusion. It is used for tests that only care about the
// safety checks before an exclusion is issued and that must not depend on the result of an exclusion.
type excludeFailingAdminClient struct {
	fdbadminclient.AdminClient
}

// ExcludeProcesses always returns an error.
func (excludeFailingAdminClient) ExcludeProcesses([]fdbv1beta2.ProcessAddress) error {
	return errors.New("exclusion failed")
}
