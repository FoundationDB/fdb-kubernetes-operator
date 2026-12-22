/*
 * foundationdb_process_address_json_test.go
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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ProcessAddress JSON handling", func() {
	type wrapper struct {
		Address ProcessAddress `json:"address"`
	}

	DescribeTable(
		"round trips with encoding/json and encoding/json/v2",
		func(address string) {
			input := `{"address":"` + address + `"}`

			expected, err := ParseProcessAddress(address)
			Expect(err).NotTo(HaveOccurred())

			for name, unmarshal := range map[string]func([]byte, any) error{
				"v1": func(data []byte, v any) error { return jsonv1.Unmarshal(data, v) },
				"v2": func(data []byte, v any) error { return jsonv2.Unmarshal(data, v) },
			} {
				parsed := wrapper{}
				Expect(unmarshal([]byte(input), &parsed)).To(Succeed(), name)
				Expect(parsed.Address).To(Equal(expected), name)
			}

			for name, marshal := range map[string]func(any) ([]byte, error){
				"v1": jsonv1.Marshal,
				"v2": func(v any) ([]byte, error) { return jsonv2.Marshal(v) },
			} {
				out, marshalErr := marshal(wrapper{Address: expected})
				Expect(marshalErr).NotTo(HaveOccurred(), name)
				Expect(string(out)).To(MatchJSON(`{"address":"`+expected.String()+`"}`), name)
			}
		},
		Entry("IPv4 with port", "192.168.0.1:4500"),
		Entry("IPv4 with port and tls flag", "192.168.0.1:4500:tls"),
		Entry("IPv4 without port", "192.168.0.1"),
		Entry("IPv6 with port", "[2001:db8::1]:4500"),
		Entry("IPv6 with port and tls flag", "[2001:db8::1]:4500:tls"),
		Entry("DNS name with port", "fdb.example.com:4500"),
		Entry("DNS name with port from hostname", "fdb.example.com:4500(fromHostname)"),
		Entry(
			"DNS name with port, tls and from hostname",
			"fdb.example.com:4500:tls(fromHostname)",
		),
	)

	DescribeTable("returns an error for invalid input",
		func(input string) {
			Expect(jsonv1.Unmarshal([]byte(input), &wrapper{})).NotTo(Succeed())
			Expect(jsonv2.Unmarshal([]byte(input), &wrapper{})).NotTo(Succeed())
		},
		Entry("empty address", `{"address":""}`),
		Entry("invalid port", `{"address":"192.168.0.1:notaport"}`),
		Entry("number instead of string", `{"address":4500}`),
		Entry("object instead of string", `{"address":{}}`),
	)

	It("handles escaped characters in the JSON string", func() {
		// \u0031 is an escaped "1".
		input := []byte(`{"address":"\u0031\u0039\u0032.168.0.1:4500"}`)

		parsedV1 := wrapper{}
		Expect(jsonv1.Unmarshal(input, &parsedV1)).To(Succeed())
		Expect(parsedV1.Address.String()).To(Equal("192.168.0.1:4500"))

		parsedV2 := wrapper{}
		Expect(jsonv2.Unmarshal(input, &parsedV2)).To(Succeed())
		Expect(parsedV2.Address.String()).To(Equal("192.168.0.1:4500"))
	})

	It("leaves the address untouched for a JSON null", func() {
		input := []byte(`{"address":null}`)

		parsedV1 := wrapper{}
		Expect(jsonv1.Unmarshal(input, &parsedV1)).To(Succeed())
		Expect(parsedV1.Address).To(Equal(ProcessAddress{}))

		parsedV2 := wrapper{}
		Expect(jsonv2.Unmarshal(input, &parsedV2)).To(Succeed())
		Expect(parsedV2.Address).To(Equal(ProcessAddress{}))
	})
})
