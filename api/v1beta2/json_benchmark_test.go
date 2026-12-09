/*
 * json_benchmark_test.go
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
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
)

// benchmarkDocument describes a JSON document that is parsed into a freshly allocated target.
type benchmarkDocument struct {
	name      string
	file      string
	newTarget func() any
}

func benchmarkDocuments() []benchmarkDocument {
	docs := []benchmarkDocument{
		{
			"status_7_1",
			filepath.Join("testdata", "fdb_status_7_1_rc1.json"),
			func() any { return &FoundationDBStatus{} },
		},
		{
			"status_unreachable",
			filepath.Join("testdata", "unreachable_test_processes.json"),
			func() any { return &FoundationDBStatus{} },
		},
		{
			"backup_status",
			filepath.Join("testdata", "fdbbackup_status_6_2.json"),
			func() any { return &FoundationDBLiveBackupStatus{} },
		},
	}

	// Allows to benchmark a larger status document, e.g.:
	// BENCH_STATUS_FILE=/tmp/big_status.json go test ./api/v1beta2 -run '^$' -bench JSON -benchmem
	if extra := os.Getenv("BENCH_STATUS_FILE"); extra != "" {
		docs = append(
			docs,
			benchmarkDocument{"custom_status", extra, func() any { return &FoundationDBStatus{} }},
		)
	}

	return docs
}

func BenchmarkJSONUnmarshal(b *testing.B) {
	for _, doc := range benchmarkDocuments() {
		content, err := os.ReadFile(doc.file)
		if err != nil {
			b.Fatal(err)
		}

		b.Run(doc.name+"/v1", func(b *testing.B) {
			b.SetBytes(int64(len(content)))
			b.ReportAllocs()
			for b.Loop() {
				if err := jsonv1.Unmarshal(content, doc.newTarget()); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(doc.name+"/v2", func(b *testing.B) {
			b.SetBytes(int64(len(content)))
			b.ReportAllocs()
			for b.Loop() {
				if err := jsonv2.Unmarshal(content, doc.newTarget()); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(doc.name+"/v2_compat", func(b *testing.B) {
			b.SetBytes(int64(len(content)))
			b.ReportAllocs()
			for b.Loop() {
				if err := jsonv2.Unmarshal(
					content,
					doc.newTarget(),
					jsonv1.DefaultOptionsV1(),
				); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkJSONMarshal(b *testing.B) {
	for _, doc := range benchmarkDocuments() {
		content, err := os.ReadFile(doc.file)
		if err != nil {
			b.Fatal(err)
		}

		target := doc.newTarget()
		if err := jsonv1.Unmarshal(content, target); err != nil {
			b.Fatal(err)
		}

		b.Run(doc.name+"/v1", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := jsonv1.Marshal(target); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(doc.name+"/v2", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := jsonv2.Marshal(target); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(doc.name+"/v2_compat", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := jsonv2.Marshal(
					target,
					jsonv1.DefaultOptionsV1(),
					jsonv2.Deterministic(true),
				); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
