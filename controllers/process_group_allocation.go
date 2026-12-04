/*
 * process_group_allocation.go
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

import fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"

type replacementAdmission struct {
	canReplace func(fdbv1beta2.ProcessClass) bool
	blocked    bool
}

func getReplacementAdmission(
	cluster *fdbv1beta2.FoundationDBCluster,
) (*replacementAdmission, error) {
	admission := &replacementAdmission{}
	if len(cluster.Spec.AutomationOptions.MaxSurplusProcessGroups) == 0 {
		return admission, nil
	}

	desired, err := cluster.GetProcessCountsWithDefaults()
	if err != nil {
		return nil, err
	}
	current := fdbv1beta2.CreateProcessCountsFromProcessGroupStatus(cluster.Status.ProcessGroups, false).
		Map()
	allocated := fdbv1beta2.CreateProcessCountsFromProcessGroupStatus(cluster.Status.ProcessGroups, true).
		Map()
	desiredCounts := desired.Map()
	admission.canReplace = func(processClass fdbv1beta2.ProcessClass) bool {
		surplus, limited := cluster.Spec.AutomationOptions.MaxSurplusProcessGroups[processClass]
		if !limited {
			return true
		}
		// Removing an excess group needs no successor. Otherwise, reserve existing desired-count
		// deficits before admitting another replacement; each removal remains counted until retirement.
		if current[processClass] <= max(0, desiredCounts[processClass]) &&
			allocated[processClass]-current[processClass] >= int(surplus) {
			admission.blocked = true
			return false
		}
		current[processClass]--
		return true
	}
	return admission, nil
}
