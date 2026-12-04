/*
 * process_group_surplus_test.go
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
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
)

var _ = Describe("[api] process group surplus limits", func() {
	DescribeTable(
		"validates configured process classes and nonnegative limits",
		func(limitsYAML, expectedError string) {
			manifest := fmt.Sprintf(`spec:
  version: %s
  databaseConfiguration:
    storageEngine: ssd-2
  automationOptions:
    maxSurplusProcessGroups: %s
`, Versions.Default.String(), limitsYAML)
			cluster := &FoundationDBCluster{}
			decoder := yamlutil.NewYAMLOrJSONDecoder(strings.NewReader(manifest), 1024)
			Expect(decoder.Decode(cluster)).To(Succeed())
			if expectedError == "" {
				Expect(cluster.Validate(nil)).To(Succeed())
				return
			}
			Expect(cluster.Validate(nil)).To(MatchError(ContainSubstring(expectedError)))
		},
		Entry(
			"zero and positive limits can be configured independently",
			"{storage: 0, log: 2}",
			"",
		),
		Entry("negative limits are invalid",
			"{storage: -1}",
			"maxSurplusProcessGroups[storage] must be nonnegative"),
		Entry("unknown classes cannot silently leave the intended class uncapped",
			"{storag: 1}",
			"maxSurplusProcessGroups[storag] is not a supported process class"),
		Entry("the general template class is not an allocatable process class",
			"{general: 1}",
			"maxSurplusProcessGroups[general] is not a supported process class"),
	)
})
