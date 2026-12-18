/*
 * foundationdb_process_class_test.go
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
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ProcessClass", func() {
	DescribeTable("IsStateless",
		func(class ProcessClass, expected bool) {
			Expect(class.IsStateless()).To(Equal(expected))
		},
		Entry("stateless", ProcessClassStateless, true),
		Entry("cluster_controller", ProcessClassClusterController, true),
		Entry("proxy", ProcessClassProxy, true),
		Entry("commit_proxy", ProcessClassCommitProxy, true),
		Entry("grv_proxy", ProcessClassGrvProxy, true),
		Entry("storage", ProcessClassStorage, false),
		Entry("log", ProcessClassLog, false),
		Entry("transaction", ProcessClassTransaction, false),
		Entry("coordinator", ProcessClassCoordinator, false),
		Entry("general", ProcessClassGeneral, false),
		Entry("backup", ProcessClassBackup, false),
	)

	DescribeTable(
		"AllStateless",
		func(classes []ProcessClass, expected bool) {
			Expect(AllStateless(slices.Values(classes))).To(Equal(expected))
		},
		Entry("no classes", []ProcessClass{}, false),
		Entry(
			"only stateless classes",
			[]ProcessClass{ProcessClassStateless, ProcessClassCommitProxy},
			true,
		),
		Entry(
			"stateless and storage",
			[]ProcessClass{ProcessClassStateless, ProcessClassStorage},
			false,
		),
		Entry("only storage", []ProcessClass{ProcessClassStorage}, false),
		Entry("general", []ProcessClass{ProcessClassGeneral}, false),
	)
})
