/*
 * json_parity_test.go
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

package fdbclient

import (
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
	"os"
	"path/filepath"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// These tests make sure that parsing the machine-readable status with encoding/json/v2 yields exactly the same
// result as encoding/json (v1). If they diverge, the status parsing would change behaviour.
var _ = Describe("json v1 and v2 parity", func() {
	DescribeTable(
		"parses status documents identically",
		func(file string, newTarget func() any) {
			content, err := os.ReadFile(filepath.Join("..", "api", "v1beta2", "testdata", file))
			Expect(err).NotTo(HaveOccurred())

			v1Target := newTarget()
			Expect(jsonv1.Unmarshal(content, v1Target)).To(Succeed())

			v2Target := newTarget()
			Expect(jsonv2.Unmarshal(content, v2Target)).To(Succeed())

			Expect(v2Target).To(Equal(v1Target))
		},
		Entry("FDB status 7.1", "fdb_status_7_1_rc1.json", func() any {
			return &fdbv1beta2.FoundationDBStatus{}
		}),
		Entry(
			"FDB status with unreachable processes",
			"unreachable_test_processes.json",
			func() any {
				return &fdbv1beta2.FoundationDBStatus{}
			},
		),
		Entry("FDB backup status 6.2", "fdbbackup_status_6_2.json", func() any {
			return &fdbv1beta2.FoundationDBLiveBackupStatus{}
		}),
	)

	It("parses the status document from BENCH_STATUS_FILE identically", func() {
		file := os.Getenv("BENCH_STATUS_FILE")
		if file == "" {
			Skip("BENCH_STATUS_FILE is not set")
		}

		content, err := os.ReadFile(file)
		Expect(err).NotTo(HaveOccurred())

		v1Target := &fdbv1beta2.FoundationDBStatus{}
		Expect(jsonv1.Unmarshal(content, v1Target)).To(Succeed())

		v2Target := &fdbv1beta2.FoundationDBStatus{}
		Expect(jsonv2.Unmarshal(content, v2Target)).To(Succeed())

		Expect(v2Target).To(Equal(v1Target))
	})
})
