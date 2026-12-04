/*
 * replace_misconfigured_process_groups.go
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
	"time"

	"github.com/go-logr/logr"

	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/replacements"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
)

// replaceMisconfiguredProcessGroups identifies processes that need to be replaced in
// order to bring up new processes with different configuration.
type replaceMisconfiguredProcessGroups struct{}

// reconcile runs the reconciler's work.
func (c replaceMisconfiguredProcessGroups) reconcile(
	ctx context.Context,
	r *FoundationDBClusterReconciler,
	cluster *fdbv1beta2.FoundationDBCluster,
	_ *fdbv1beta2.FoundationDBStatus,
	logger logr.Logger,
) *requeue {
	// During an ongoing version incompatible upgrade, we don't want to replace process groups because they are misconfigured,
	// This could lead to some side effects and delay the upgrade process. It's better up perform the replacements after
	// the cluster is upgraded.
	if cluster.IsBeingUpgradedWithVersionIncompatibleVersion() {
		logger.Info(
			"Replacements because of misconfiguration are skipped because of an ongoing version incompatible upgrade",
		)
		return &requeue{
			message:        "Replacements because of misconfiguration are skipped because of an ongoing version incompatible upgrade",
			delayedRequeue: true,
			delay:          5 * time.Second,
		}
	}

	// If the cluster is currently in the process to enable or disable TLS, we wait with pod updates to prevent
	// additional configuration changes in one step.
	if cluster.Status.RequiredAddresses.TLS && cluster.Status.RequiredAddresses.NonTLS {
		logger.Info(
			"Replacements because of misconfiguration are skipped because of an ongoing TLS conversion",
		)
		return &requeue{
			message:        "Replacements because of misconfiguration are skipped because of an ongoing TLS conversion",
			delayedRequeue: true,
			delay:          5 * time.Second,
		}
	}

	admission, err := getReplacementAdmission(cluster)
	if err != nil {
		return &requeue{curError: err, delayedRequeue: true, delay: 30 * time.Second}
	}
	hasReplacements, err := replacements.ReplaceMisconfiguredProcessGroups(
		ctx,
		r.PodLifecycleManager,
		r,
		logger,
		cluster,
		r.ReplaceOnSecurityContextChange,
		admission.canReplace,
	)
	if err != nil {
		return &requeue{curError: err}
	}

	if hasReplacements {
		err = r.updateOrApply(ctx, cluster)
		if err != nil {
			return &requeue{curError: err}
		}

		logger.Info("Replacements have been updated in the cluster status")
	}

	if admission.blocked {
		return &requeue{
			message:        "Replacements are waiting for process group allocation headroom",
			delayedRequeue: true,
			delay:          30 * time.Second,
		}
	}
	return nil
}
