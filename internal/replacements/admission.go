/*
 * admission.go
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

package replacements

import (
	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/go-logr/logr"
)

type surplusBudget struct {
	limits    map[fdbv1beta2.ProcessClass]fdbv1beta2.ProcessGroupSurplusLimit
	desired   map[fdbv1beta2.ProcessClass]int
	current   map[fdbv1beta2.ProcessClass]int
	allocated map[fdbv1beta2.ProcessClass]int
}

func newSurplusBudget(
	cluster *fdbv1beta2.FoundationDBCluster,
) (surplusBudget, error) {
	budget := surplusBudget{limits: cluster.Spec.AutomationOptions.MaxSurplusProcessGroups}
	if len(budget.limits) == 0 {
		return budget, nil
	}

	desired, err := cluster.GetProcessCountsWithDefaults()
	if err != nil {
		return budget, err
	}
	budget.desired = desired.Map()
	budget.current = fdbv1beta2.CreateProcessCountsFromProcessGroupStatus(cluster.Status.ProcessGroups, false).
		Map()
	budget.allocated = fdbv1beta2.CreateProcessCountsFromProcessGroupStatus(cluster.Status.ProcessGroups, true).
		Map()
	return budget, nil
}

// tryReserve consumes capacity for a selected replacement. Call it after eligibility and concurrency
// checks, immediately before marking the group for removal. The removal mark preserves the reservation
// when the next selection pass reconstructs its budget from status.
func (budget *surplusBudget) tryReserve(
	logger logr.Logger,
	processClass fdbv1beta2.ProcessClass,
) bool {
	surplus, limited := budget.limits[processClass]
	if !limited {
		return true
	}
	// Removing an excess group needs no successor. Otherwise, reserve existing desired-count
	// deficits before admitting another replacement; each removal remains counted until retirement.
	if budget.current[processClass] <= max(0, budget.desired[processClass]) &&
		budget.allocated[processClass]-budget.current[processClass] >= int(surplus) {
		logger.Info(
			"Replacement is waiting for process group allocation headroom",
			"limitReason", "surplus",
			"processClass", processClass,
			"currentCount", budget.current[processClass],
			"allocatedCount", budget.allocated[processClass],
			"desiredCount", max(0, budget.desired[processClass]),
			"maxSurplusProcessGroups", surplus,
		)
		return false
	}
	budget.current[processClass]--
	return true
}
