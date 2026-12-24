/*
 * admin_client_test.go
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
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	fdberrors "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/errors"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/metrics"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
)

var _ = Describe("admin_client_test", func() {
	When("parsing the connection string", func() {
		DescribeTable("it should return the correct connection string",
			func(input string, expected string) {
				connectingString, err := fdbv1beta2.ParseConnectionString(
					cleanConnectionStringOutput(input),
				)
				Expect(err).NotTo(HaveOccurred())
				Expect(connectingString.String()).To(Equal(expected))
			},
			Entry(
				"with a correct response from FDB",
				">>> option on ACCESS_SYSTEM_KEYS\\nOption enabled for all transactions\\n>>> get \\\\xff/coordinators\\n`\\\\xff/coordinators' is `fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,100.82.122.125:4500:tls,100.82.76.240:4500:tls'\\n",
				"fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,100.82.122.125:4500:tls,100.82.76.240:4500:tls",
			),

			Entry(
				"without the byte string response",
				"fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,100.82.122.125:4500:tls,100.82.76.240:4500:tls",
				"fdb_cluster_52v1bpr8:rhUbBjrtyweZBQO1U3Td81zyP9d46yEh@100.82.81.253:4500:tls,100.82.71.5:4500:tls,100.82.119.151:4500:tls,100.82.122.125:4500:tls,100.82.76.240:4500:tls",
			),
		)
	})

	When("getting the log dir parameter", func() {
		DescribeTable("it should return the correct format of the log dir paramater",
			func(cmd cliCommand, expected string) {
				Expect(cmd.getLogDirParameter()).To(Equal(expected))
			},
			Entry("no binary set",
				cliCommand{
					binary: "",
				},
				"--log-dir",
			),
			Entry("fdbcli binary set",
				cliCommand{
					binary: fdbcliStr,
				},
				"--log-dir",
			),
			Entry("fdbbackup binary set",
				cliCommand{
					binary: fdbbackupStr,
				},
				"--logdir",
			),
			Entry("fdbrestore binary set",
				cliCommand{
					binary: fdbrestoreStr,
				},
				"--logdir",
			),
		)
	})

	When("getting the binary name", func() {
		DescribeTable("it should return the correct binary name",
			func(cmd cliCommand, expected string) {
				Expect(cmd.getBinary()).To(Equal(expected))
			},
			Entry("no binary set",
				cliCommand{
					binary: "",
				},
				fdbcliStr,
			),
			Entry("fdbcli binary set",
				cliCommand{
					binary: fdbcliStr,
				},
				fdbcliStr,
			),
			Entry("fdbbackup binary set",
				cliCommand{
					binary: fdbbackupStr,
				},
				fdbbackupStr,
			),
			Entry("fdbrestore binary set",
				cliCommand{
					binary: fdbrestoreStr,
				},
				fdbrestoreStr,
			),
		)
	})

	When("checking if the binary is fdbcli", func() {
		DescribeTable("it should return the correct output",
			func(cmd cliCommand, expected bool) {
				Expect(cmd.isFdbCli()).To(Equal(expected))
			},
			Entry("no binary set",
				cliCommand{
					binary: "",
				},
				true,
			),
			Entry("fdbcli binary set",
				cliCommand{
					binary: fdbcliStr,
				},
				true,
			),
			Entry("fdbbackup binary set",
				cliCommand{
					binary: fdbbackupStr,
				},
				false,
			),
			Entry("fdbrestore binary set",
				cliCommand{
					binary: fdbrestoreStr,
				},
				false,
			),
		)
	})

	When("getting the version to run the command", func() {
		DescribeTable("it should return the correct output",
			func(cmd cliCommand, cluster *fdbv1beta2.FoundationDBCluster, expected string) {
				Expect(cmd.getVersion(cluster)).To(Equal(expected))
			},
			Entry("version is set set",
				cliCommand{
					version: "7.1.15",
				},
				nil,
				"7.1.15",
			),
			Entry("version is not set and running version is defined",
				cliCommand{},
				&fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: "7.1.25",
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: "7.1.15",
					},
				},
				"7.1.15",
			),
			Entry("version is not set and running version is  not defined",
				cliCommand{},
				&fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: "7.1.25",
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: "",
					},
				},
				"7.1.25",
			),
		)
	})

	DescribeTable(
		"getting the args for the command",
		func(command cliCommand, client *cliAdminClient, traceOption string, traceFormat string, expectedArgs []string, expectedTimeout time.Duration) {
			Expect(client).NotTo(BeNil())
			if traceOption != "" {
				GinkgoT().Setenv(fdbv1beta2.EnvNameFDBTraceLogDirPath, traceOption)
			}
			if traceFormat != "" {
				GinkgoT().Setenv("FDB_NETWORK_OPTION_TRACE_FORMAT", traceFormat)
			}

			args, timeout := client.getArgsAndTimeout(command, "test")
			Expect(timeout).To(Equal(expectedTimeout))
			Expect(args).To(HaveExactElements(expectedArgs))
		},
		Entry("using fdbcli and trace options are disabled",
			cliCommand{
				args:              []string{"--version"},
				version:           "7.1.25",
				timeout:           1 * time.Second,
				ignoreClusterFile: true,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"",
			"",
			[]string{
				"--version",
				"--timeout",
				"1",
			},
			2*time.Second,
		),
		Entry("using fdbcli and trace options are disabled",
			cliCommand{
				command: "maintenance off",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"",
			"",
			[]string{
				"--exec",
				"maintenance off",
				"-C",
				"test",
				"--timeout",
				"1",
			},
			2*time.Second,
		),
		Entry("using fdbcli and trace options are enabled",
			cliCommand{
				command: "maintenance off",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"",
			[]string{
				"--exec",
				"maintenance off",
				"-C",
				"test",
				"--log",
				"--trace_format",
				"xml",
				"--log-dir",
				"/tmp",
				"--timeout",
				"1",
			},
			2*time.Second,
		),
		Entry("using fdbcli and trace options are enabled with a different format",
			cliCommand{
				command: "maintenance off",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"json",
			[]string{
				"--exec",
				"maintenance off",
				"-C",
				"test",
				"--log",
				"--trace_format",
				"json",
				"--log-dir",
				"/tmp",
				"--timeout",
				"1",
			},
			2*time.Second,
		),
		Entry("using fdbcli and trace options are disabled and client knobs are passed",
			cliCommand{
				command: "maintenance off",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
				knobs:   []string{"--knob-testing=1"},
			},
			"",
			"",
			[]string{
				"--exec",
				"maintenance off",
				"-C",
				"test",
				"--timeout",
				"1",
			},
			2*time.Second,
		),
		// Tests for fdbrestore
		Entry("using fdbrestore and trace options are disabled",
			cliCommand{
				binary:  fdbrestoreStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"",
			"",
			[]string{
				"--exec",
				"status",
				"--dest_cluster_file",
				"test",
			},
			1*time.Second,
		),
		Entry("using fdbrestore and trace options are enabled",
			cliCommand{
				binary:  fdbrestoreStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"",
			[]string{
				"--exec",
				"status",
				"--dest_cluster_file",
				"test",
				"--log",
				"--logdir",
				"/tmp",
			},
			1*time.Second,
		),
		Entry("using fdbrestore and trace options are enabled and a different format is set",
			cliCommand{
				binary:  fdbrestoreStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"json",
			[]string{
				"--exec",
				"status",
				"--dest_cluster_file",
				"test",
				"--log",
				"--logdir",
				"/tmp",
			},
			1*time.Second,
		),
		Entry("using fdbrestore and trace options are disabled and client knobs are set",
			cliCommand{
				binary:  fdbrestoreStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
				knobs:   []string{"--knob-testing=1"},
			},
			"",
			"",
			[]string{
				"--exec",
				"status",
				"--dest_cluster_file",
				"test",
				"--knob-testing=1",
			},
			1*time.Second,
		),
		// Tests for fdbbackup
		Entry("using fdbbackup and trace options are disabled",
			cliCommand{
				binary:  fdbbackupStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"",
			"",
			[]string{
				"--exec",
				"status",
				"-C",
				"test",
			},
			1*time.Second,
		),
		Entry("using fdbbackup and trace options are enabled",
			cliCommand{
				binary:  fdbbackupStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"",
			[]string{
				"--exec",
				"status",
				"-C",
				"test",
				"--log",
				"--logdir",
				"/tmp",
			},
			1*time.Second,
		),
		Entry("using fdbbackup and trace options are enabled and a different format is set",
			cliCommand{
				binary:  fdbbackupStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
			},
			"/tmp",
			"json",
			[]string{
				"--exec",
				"status",
				"-C",
				"test",
				"--log",
				"--logdir",
				"/tmp",
			},
			1*time.Second,
		),
		Entry("using fdbbackup and trace options are disabled and client knobs are set",
			cliCommand{
				binary:  fdbbackupStr,
				command: "status",
				version: "7.1.25",
				timeout: 1 * time.Second,
			},
			&cliAdminClient{
				Cluster: nil,
				log:     logr.Discard(),
				knobs:   []string{"--knob-testing=1"},
			},
			"",
			"",
			[]string{
				"--exec",
				"status",
				"-C",
				"test",
				"--knob-testing=1",
			},
			1*time.Second,
		),
	)

	When("getting the protocol version from fdbcli", func() {
		var mockRunner *mockCommandRunner
		var protocolVersion string
		var err error

		JustBeforeEach(func() {
			cliClient := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					UID: types.UID("1234"),
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			protocolVersion, err = cliClient.GetProtocolVersion("7.1.21")
		})

		When("the fdbcli call returns the expected output", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: nil,
					mockedOutput: []string{`fdbcli --version
FoundationDB CLI 7.1 (v7.1.21)
source version e9f38c7169d21dde901b7b9408e1c5a8df182d64
protocol fdb00b071010000`,
					},
				}
			})

			It("should report the protocol version", func() {
				Expect(protocolVersion).To(Equal("fdb00b071010000"))
				Expect(err).NotTo(HaveOccurred())
				Expect(mockRunner.receivedBinary[0]).To(Equal("7.1/" + fdbcliStr))
				Expect(mockRunner.receivedArgs[0]).To(ContainElements("--version"))
			})
		})

		When("an error is returned", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: []error{
						errors.New("boom"),
					},
					mockedOutput: []string{`fdbcli --version
FoundationDB CLI 7.1 (v7.1.21)
source version e9f38c7169d21dde901b7b9408e1c5a8df182d64
protocol fdb00b071010000`,
					},
				}
			})

			It("should report the error", func() {
				Expect(protocolVersion).To(Equal(""))
				Expect(err).To(HaveOccurred())
				Expect(mockRunner.receivedBinary[0]).To(Equal("7.1/" + fdbcliStr))
				Expect(mockRunner.receivedArgs[0]).To(ContainElements("--version"))
			})
		})

		When("the protocol version is missing", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: []error{
						errors.New("boom"),
					},
					mockedOutput: []string{""},
				}
			})

			It("should report the error", func() {
				Expect(protocolVersion).To(Equal(""))
				Expect(err).To(HaveOccurred())
				Expect(mockRunner.receivedBinary[0]).To(Equal("7.1/" + fdbcliStr))
				Expect(mockRunner.receivedArgs[0]).To(ContainElements("--version"))
			})
		})
	})

	When("locating release candidate binaries", func() {
		const version = "7.3.69018-rc1"
		var tmpDir string

		BeforeEach(func() {
			tmpDir = GinkgoT().TempDir()
			GinkgoT().Setenv("FDB_BINARY_DIR", tmpDir)
			Expect(os.Mkdir(path.Join(tmpDir, "7.3"), 0700)).To(Succeed())
			Expect(os.WriteFile(path.Join(tmpDir, "7.3", fdbcliStr), nil, 0700)).To(Succeed())
		})

		It("supports the init container's major.minor layout", func() {
			client := &cliAdminClient{}
			Expect(client.VersionSupported(version)).To(BeTrue())
		})

		It("prefers the release candidate directory when both exist", func() {
			dir := path.Join(tmpDir, version)
			Expect(os.Mkdir(dir, 0700)).To(Succeed())
			Expect(os.WriteFile(path.Join(dir, fdbcliStr), nil, 0700)).To(Succeed())
			Expect(getBinaryPath(fdbcliStr, version)).To(Equal(path.Join(dir, fdbcliStr)))
		})
	})

	When("validating if the version is supported", func() {
		var mockRunner *mockCommandRunner
		var supported bool
		var err error

		JustBeforeEach(func() {
			cliClient := &cliAdminClient{
				Cluster:   nil,
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			supported, err = cliClient.VersionSupported(fdbv1beta2.Versions.Default.String())
		})

		When("the binary does not exist", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError:  nil,
					mockedOutput: []string{""},
				}
			})

			It("should return an error", func() {
				Expect(supported).To(BeFalse())
				Expect(err).To(HaveOccurred())
			})
		})

		When("the binary exists", func() {
			BeforeEach(func() {
				tmpDir := GinkgoT().TempDir()
				GinkgoT().Setenv("FDB_BINARY_DIR", tmpDir)

				binaryDir := path.Join(tmpDir, fdbv1beta2.Versions.Default.GetBinaryVersion())
				Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
				_, err := os.Create(path.Join(binaryDir, fdbcliStr))
				Expect(err).NotTo(HaveOccurred())

				mockRunner = &mockCommandRunner{
					mockedError:  nil,
					mockedOutput: []string{""},
				}
			})

			It("should return that the version is supported", func() {
				Expect(supported).To(BeTrue())
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	When("getting the status from a cluster that is being upgraded", func() {
		var mockRunner *mockCommandRunner
		var status *fdbv1beta2.FoundationDBStatus
		var err error
		var oldBinary, newBinary string

		JustBeforeEach(func() {
			cliClient := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: fdbv1beta2.Versions.NextMajorVersion.String(),
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: fdbv1beta2.Versions.Default.String(),
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			status, err = cliClient.getStatus()
		})

		BeforeEach(func() {
			tmpDir := GinkgoT().TempDir()
			GinkgoT().Setenv("FDB_BINARY_DIR", tmpDir)

			binaryDir := path.Join(tmpDir, fdbv1beta2.Versions.Default.GetBinaryVersion())
			Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
			oldBinary = path.Join(binaryDir, fdbcliStr)
			_, err := os.Create(oldBinary)
			Expect(err).NotTo(HaveOccurred())

			binaryDir = path.Join(tmpDir, fdbv1beta2.Versions.NextMajorVersion.GetBinaryVersion())
			Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
			newBinary = path.Join(binaryDir, fdbcliStr)
			_, err = os.Create(newBinary)
			Expect(err).NotTo(HaveOccurred())
		})

		When("the old version returns the correct result", func() {
			BeforeEach(func() {
				inputStatus := &fdbv1beta2.FoundationDBStatus{
					Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
						DatabaseStatus: fdbv1beta2.FoundationDBStatusClientDBStatus{
							Available: true,
						},
					},
					Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
						Processes: map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
							"1": {},
						},
					},
				}

				out, err := json.Marshal(inputStatus)
				Expect(err).NotTo(HaveOccurred())

				mockRunner = &mockCommandRunner{
					mockedError:  nil,
					mockedOutput: []string{string(out)},
				}
			})

			It("should return the correct status", func() {
				Expect(status).NotTo(BeNil())
				Expect(status.Cluster.Processes).To(HaveLen(1))
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the old version returns the wrong result", func() {
			emptyStatus := &fdbv1beta2.FoundationDBStatus{}

			emptyOut, err := json.Marshal(emptyStatus)
			Expect(err).NotTo(HaveOccurred())

			inputStatus := &fdbv1beta2.FoundationDBStatus{
				Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
					DatabaseStatus: fdbv1beta2.FoundationDBStatusClientDBStatus{
						Available: true,
					},
				},
				Cluster: fdbv1beta2.FoundationDBStatusClusterInfo{
					Processes: map[fdbv1beta2.ProcessGroupID]fdbv1beta2.FoundationDBStatusProcessInfo{
						"1": {},
					},
				},
			}

			statusOut, err := json.Marshal(inputStatus)
			Expect(err).NotTo(HaveOccurred())

			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: nil,
					mockedOutputPerBinary: map[string]string{
						oldBinary: string(emptyOut),
						newBinary: string(statusOut),
					},
				}
			})

			It("should return the correct status", func() {
				Expect(status).NotTo(BeNil())
				Expect(status.Cluster.Processes).To(HaveLen(1))
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	When("excluding a set of processes", func() {
		var mockRunner *mockCommandRunner
		var useNonBlockingExcludes bool

		JustBeforeEach(func() {
			interactionMode := fdbv1beta2.DatabaseInteractionModeFdbcli
			cluster := &fdbv1beta2.FoundationDBCluster{
				Spec: fdbv1beta2.FoundationDBClusterSpec{
					Version: "6.3.25",
					AutomationOptions: fdbv1beta2.FoundationDBClusterAutomationOptions{
						UseNonBlockingExcludes:  new(useNonBlockingExcludes),
						DatabaseInteractionMode: &interactionMode,
					},
				},
			}

			cliClient := &cliAdminClient{
				Cluster:   cluster,
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			Expect(cliClient.ExcludeProcesses([]fdbv1beta2.ProcessAddress{{
				IPAddress: net.ParseIP("127.0.0.1"),
				Port:      4500,
			}})).NotTo(HaveOccurred())
		})

		BeforeEach(func() {
			tmpDir := GinkgoT().TempDir()
			GinkgoT().Setenv("FDB_BINARY_DIR", tmpDir)

			binaryDir := path.Join(tmpDir, "6.3")
			Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
			_, err := os.Create(path.Join(binaryDir, fdbcliStr))
			Expect(err).NotTo(HaveOccurred())

			mockRunner = &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}
		})

		When("the cluster specifies that blocking exclusions should be used", func() {
			It("should return that the exclusion command is called without no_wait", func() {
				Expect(mockRunner.receivedArgs[0]).To(ContainElement("exclude 127.0.0.1"))
			})
		})

		When("the cluster specifies that non-blocking exclusions should be used", func() {
			BeforeEach(func() {
				useNonBlockingExcludes = true
			})

			It("should return that the exclusion command is called with no_wait", func() {
				Expect(mockRunner.receivedArgs[0]).To(ContainElement("exclude no_wait 127.0.0.1"))
			})
		})
	})

	When("getting the version from the reachable coordinators", func() {
		var mockRunner *mockCommandRunner
		var version, previousBinary, newBinary, quorumReachableStatus, quorumNotReachableStatus string
		var err error
		previousVersion := "7.1.55"
		newVersion := "7.3.33"

		JustBeforeEach(func() {
			cliClient := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: newVersion,
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: previousVersion,
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			version = cliClient.GetVersionFromReachableCoordinators()
		})

		BeforeEach(func() {
			tmpDir := GinkgoT().TempDir()
			GinkgoT().Setenv("FDB_BINARY_DIR", tmpDir)

			binaryDir := path.Join(tmpDir, "7.1")
			Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
			previousBinary = path.Join(binaryDir, fdbcliStr)
			_, err := os.Create(previousBinary)
			Expect(err).NotTo(HaveOccurred())

			binaryDir = path.Join(tmpDir, "7.3")
			Expect(os.MkdirAll(binaryDir, 0700)).NotTo(HaveOccurred())
			newBinary = path.Join(binaryDir, fdbcliStr)
			_, err = os.Create(newBinary)
			Expect(err).NotTo(HaveOccurred())

			quorumReachable := &fdbv1beta2.FoundationDBStatus{
				Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
					DatabaseStatus: fdbv1beta2.FoundationDBStatusClientDBStatus{
						Available: true,
					},
					Coordinators: fdbv1beta2.FoundationDBStatusCoordinatorInfo{
						QuorumReachable: true,
					},
				},
			}
			quorumReachableStatusOut, err := json.Marshal(quorumReachable)
			Expect(err).NotTo(HaveOccurred())
			quorumReachableStatus = string(quorumReachableStatusOut)

			quorumNotReachable := &fdbv1beta2.FoundationDBStatus{
				Client: fdbv1beta2.FoundationDBStatusLocalClientInfo{
					Coordinators: fdbv1beta2.FoundationDBStatusCoordinatorInfo{
						QuorumReachable: false,
					},
				},
			}
			quorumNotReachableStatusOut, err := json.Marshal(quorumNotReachable)
			Expect(err).NotTo(HaveOccurred())
			quorumNotReachableStatus = string(quorumNotReachableStatusOut)
		})

		When(
			"the fdbcli call for the previous version returns that the quorum is reachable",
			func() {
				BeforeEach(func() {
					mockRunner = &mockCommandRunner{
						mockedError: nil,
						mockedOutputPerBinary: map[string]string{
							previousBinary: quorumReachableStatus,
							newBinary:      quorumNotReachableStatus,
						},
					}
				})

				It("should report the previous version", func() {
					Expect(version).To(Equal(previousVersion))
					Expect(err).NotTo(HaveOccurred())
					Expect(mockRunner.receivedBinary).To(HaveLen(1))
					Expect(mockRunner.receivedBinary[0]).To(HaveSuffix("7.1/" + fdbcliStr))
				})
			},
		)

		When("the fdbcli call for the new version returns that the quorum is reachable", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: nil,
					mockedOutputPerBinary: map[string]string{
						previousBinary: quorumNotReachableStatus,
						newBinary:      quorumReachableStatus,
					},
				}
			})

			It("should report the new version", func() {
				Expect(version).To(Equal(newVersion))
				Expect(err).NotTo(HaveOccurred())
				Expect(mockRunner.receivedBinary).To(HaveLen(2))
				Expect(mockRunner.receivedBinary[0]).To(HaveSuffix("7.1/" + fdbcliStr))
				Expect(mockRunner.receivedBinary[1]).To(HaveSuffix("7.3/" + fdbcliStr))
			})
		})

		When("none of the fdbcli calls returns that the quorum is reachable", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedError: nil,
					mockedOutputPerBinary: map[string]string{
						previousBinary: quorumNotReachableStatus,
						newBinary:      quorumNotReachableStatus,
					},
				}
			})

			It("should report an empty string", func() {
				Expect(version).To(BeEmpty())
				Expect(err).NotTo(HaveOccurred())
				Expect(mockRunner.receivedBinary).To(HaveLen(2))
				Expect(mockRunner.receivedBinary[0]).To(HaveSuffix("7.1/" + fdbcliStr))
				Expect(mockRunner.receivedBinary[1]).To(HaveSuffix("7.3/" + fdbcliStr))
			})
		})
	})

	When("getting the kill command", func() {
		addresses := []fdbv1beta2.ProcessAddress{{
			IPAddress: net.ParseIP("192.168.0.2"),
			Port:      4500,
		}}

		When("the cluster is upgraded ", func() {
			Expect(
				getKillCommand(addresses, true),
			).To(Equal("kill; kill 192.168.0.2:4500; sleep 1; kill 192.168.0.2:4500; sleep 5"))
		})

		When("the cluster is not upgraded", func() {
			Expect(
				getKillCommand(addresses, false),
			).To(Equal("kill; kill 192.168.0.2:4500; sleep 5"))
		})
	})

	DescribeTable(
		"starting backup",
		func(backup *fdbv1beta2.FoundationDBBackup, expectedArgs []string) {
			mockRunner := &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}

			client := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: backup.Spec.Version,
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: backup.Spec.Version,
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			Expect(client.StartBackup(backup)).To(Succeed())

			// Check basic arguments that should always be present
			args := mockRunner.receivedArgs[0]
			// The last 2 args are always the cluster file.
			Expect(args[:len(args)-2]).To(HaveExactElements(expectedArgs))
		},
		Entry(
			"version that doesn't support backup encryption without key",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.Default.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
			},
		),
		Entry(
			"version that doesn't support backup encryption with key",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.Default.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					EncryptionKeyPath:     "/tmp/test",
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
			},
		),
		Entry("version that supports backup encryption without key",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
			}),
		Entry("version that supports backup encryption with key",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					EncryptionKeyPath:     "/tmp/test",
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
				"--encryption-key-file",
				"/tmp/test",
			}),
		Entry("with partitioned log backup type",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					BackupType:            ptr.To(fdbv1beta2.BackupTypePartitionedLog),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
				"--partitioned-log-experimental",
			}),
		Entry("with partitioned log backup type with mutation log type argument",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.UsesMutationLogType.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					BackupType:            ptr.To(fdbv1beta2.BackupTypePartitionedLog),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
				"--mutation-log-type",
				"partitioned-log-experimental",
			}),
		Entry("with backup agent (default) backup type",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					BackupType:            ptr.To(fdbv1beta2.BackupTypeDefault),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
			}),
		Entry("with continuous backup mode (default)",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					SnapshotPeriodSeconds: new(60),
					BackupMode:            ptr.To(fdbv1beta2.BackupModeContinuous),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
				"-s", "60",
				"-z",
			}),
		Entry("with one-time backup mode",
			&fdbv1beta2.FoundationDBBackup{
				Spec: fdbv1beta2.FoundationDBBackupSpec{
					Version: fdbv1beta2.Versions.SupportsBackupEncryption.String(),
					BlobStoreConfiguration: &fdbv1beta2.BlobStoreConfiguration{
						AccountName: "@test",
						BackupName:  "test-backup",
					},
					BackupMode: ptr.To(fdbv1beta2.BackupModeOneTime),
				},
			}, []string{
				"start",
				"-d", "blobstore://@test:443/test-backup?bucket=fdb-backups",
				"-t", "default",
			}),
	)

	DescribeTable(
		"starting restore with different versions",
		func(version string, encryptionKeyPath string, keyRanges []fdbv1beta2.FoundationDBKeyRange, shouldHaveEncryptionFlag bool, shouldHaveKeyRanges bool) {
			mockRunner := &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}

			client := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: version,
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: version,
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			url := "blobstore://test@test-service/test-backup"

			err := client.StartRestore(url, fdbv1beta2.FoundationDBRestore{
				Spec: fdbv1beta2.FoundationDBRestoreSpec{
					KeyRanges:         keyRanges,
					EncryptionKeyPath: encryptionKeyPath,
				}})
			Expect(err).NotTo(HaveOccurred())

			Expect(mockRunner.receivedArgs[0]).To(ContainElements(
				"start",
				"-r", url,
			))

			if shouldHaveEncryptionFlag {
				Expect(
					mockRunner.receivedArgs[0],
				).To(ContainElements("--encryption-key-file", encryptionKeyPath))
			} else {
				Expect(mockRunner.receivedArgs[0]).ToNot(ContainElement("--encryption-key-file"))
			}

			// Check for key ranges based on the parameter
			if shouldHaveKeyRanges {
				Expect(mockRunner.receivedArgs[0]).To(ContainElement("-k"))
			} else {
				Expect(mockRunner.receivedArgs[0]).ToNot(ContainElement("-k"))
			}
		},
		Entry(
			"test key ranges",
			"7.1.25",
			"",
			[]fdbv1beta2.FoundationDBKeyRange{{Start: "\\x00", End: "\\xFF"}},
			false,
			true,
		),
		Entry(
			"version that doesn't support backup encryption with encryption key",
			"7.1.25",
			"/path/to/key",
			nil,
			false,
			false,
		),
		Entry(
			"version that supports backup encryption without key",
			fdbv1beta2.Versions.SupportsBackupEncryption.String(),
			"",
			nil,
			false,
			false,
		),
		Entry(
			"version that supports backup encryption with key",
			fdbv1beta2.Versions.SupportsBackupEncryption.String(),
			"/path/to/key",
			nil,
			true,
			false,
		),
	)

	DescribeTable("it should properly handle backup versions",
		func(actualBackupVersion *uint64, expectedBackupVersion string) {
			mockRunner := &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}

			client := &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: "7.3.1",
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion: "7.3.1",
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			url := "blobstore://test@test-service/test-backup"

			err := client.StartRestore(url, fdbv1beta2.FoundationDBRestore{
				Spec: fdbv1beta2.FoundationDBRestoreSpec{
					BackupVersion: actualBackupVersion,
				},
			})
			Expect(err).NotTo(HaveOccurred())

			if expectedBackupVersion != "" {
				Expect(
					mockRunner.receivedArgs[0],
				).To(ContainElements("-v", expectedBackupVersion))
			} else {
				Expect(mockRunner.receivedArgs[0]).ToNot(ContainElement("-v"))
			}

		},
		Entry("when it is passed in", new(uint64(1234567890123)), "1234567890123"),
		Entry("when it is not passed in", nil, ""),
	)

	When("changing the coordinators", func() {
		var cliClient *cliAdminClient
		var mockRunner *mockCommandRunner

		BeforeEach(func() {
			mockRunner = &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}

			cliClient = &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Name:      "test",
					Namespace: "test",
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: "7.3.1",
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion:   "7.3.1",
						ConnectionString: "abc:dfg@test:4500",
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
				fdbLibClient: &mockFdbLibClient{
					mockedOutput: []byte("abc:xyz@127.0.01:4500"),
				},
			}

			_, err := cliClient.ChangeCoordinators([]fdbv1beta2.ProcessAddress{
				{
					IPAddress: net.ParseIP("127.0.0.1"),
					Port:      4500,
				},
			})
			Expect(err).NotTo(HaveOccurred())
		})

		It("should change the coordinators and increment the counter", func() {
			Expect(mockRunner.receivedArgs).To(HaveLen(1))
			Expect(
				mockRunner.receivedArgs[0][:2],
			).To(Equal([]string{"--exec", "coordinators 127.0.0.1:4500"}))

			// The counter should have been incremented since a coordinator change occurred
			// in the JustBeforeEach block above
			counterValue := getCounterValue(
				metrics.CoordinatorChangesCounter,
				"test",
				"test",
			)
			Expect(
				counterValue,
			).To(BeNumerically(">", 0), "coordinator changes counter should be incremented after a coordinator change")
		})
	})

	When("changing the configuration", func() {
		var cliClient *cliAdminClient
		var mockRunner *mockCommandRunner
		var newDatabase bool
		var configuration *fdbv1beta2.DatabaseConfiguration
		var configurationErr error

		BeforeEach(func() {
			mockRunner = &mockCommandRunner{
				mockedError:  nil,
				mockedOutput: []string{""},
			}

			cliClient = &cliAdminClient{
				Cluster: &fdbv1beta2.FoundationDBCluster{
					Name:      "test",
					Namespace: "test",
					Spec: fdbv1beta2.FoundationDBClusterSpec{
						Version: "7.3.1",
					},
					Status: fdbv1beta2.FoundationDBClusterStatus{
						RunningVersion:   "7.3.1",
						ConnectionString: "abc:dfg@test:4500",
					},
				},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
				fdbLibClient: &mockFdbLibClient{
					mockedOutput: []byte(""),
				},
			}

		})

		JustBeforeEach(func() {
			configurationErr = cliClient.ConfigureDatabase(*configuration, newDatabase)
		})

		When("the database is not yet configured with the default configuration", func() {
			BeforeEach(func() {
				newDatabase = true
				configuration = &fdbv1beta2.DatabaseConfiguration{}
			})

			It("should configure the database", func() {
				Expect(configurationErr).NotTo(HaveOccurred())
				Expect(mockRunner.receivedArgs).To(HaveLen(1))
				Expect(
					mockRunner.receivedArgs[0][:2],
				).To(Equal([]string{"--exec", "configure new   usable_regions=0 logs=0 resolvers=0 log_routers=0 remote_logs=0 proxies=3 regions=[]"}))
			})

			When("invalid input is provided", func() {
				BeforeEach(func() {
					newDatabase = true
					configuration = &fdbv1beta2.DatabaseConfiguration{
						PerpetualStorageWiggleLocality: new("; status details\n"),
					}
				})

				It("should not configure the database and return an error", func() {
					Expect(configurationErr).To(HaveOccurred())
					Expect(mockRunner.receivedArgs).To(BeEmpty())
				})
			})
		})

		When("the database is already configured", func() {
			BeforeEach(func() {
				newDatabase = false
				configuration = &fdbv1beta2.DatabaseConfiguration{}
			})

			It("should configure the database", func() {
				Expect(configurationErr).NotTo(HaveOccurred())
				Expect(mockRunner.receivedArgs).To(HaveLen(1))
				Expect(
					mockRunner.receivedArgs[0][:2],
				).To(Equal([]string{"--exec", "configure   usable_regions=0 logs=0 resolvers=0 log_routers=0 remote_logs=0 proxies=3 regions=[]"}))
			})

			When("invalid input is provided", func() {
				BeforeEach(func() {
					newDatabase = true
					configuration = &fdbv1beta2.DatabaseConfiguration{
						PerpetualStorageWiggleLocality: new("; status details\n"),
					}
				})

				It("should not configure the database and return an error", func() {
					Expect(configurationErr).To(HaveOccurred())
					Expect(mockRunner.receivedArgs).To(BeEmpty())
				})
			})
		})

	})

	Describe("getting the restore status", func() {
		var mockRunner *mockCommandRunner
		var status string
		var err error

		JustBeforeEach(func() {
			cliClient := &cliAdminClient{
				Cluster:   &fdbv1beta2.FoundationDBCluster{},
				log:       logr.Discard(),
				cmdRunner: mockRunner,
			}

			status, err = cliClient.GetRestoreStatus()
		})

		When("no restore has ever been started", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedOutput: []string{"No restores found for tag `default'\n"},
				}
			})

			It("should return a RestoreDoesNotExist error and an empty status", func() {
				Expect(status).To(BeEmpty())
				Expect(err).To(HaveOccurred())
				Expect(fdberrors.IsRestoreDoesNotExist(err)).To(BeTrue())
			})
		})

		When("a restore is currently running", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedOutput: []string{"UID: ABCD, State: running\n"},
				}
			})

			It("should return the raw status and no error", func() {
				Expect(status).To(ContainSubstring("State: running"))
				Expect(err).NotTo(HaveOccurred())
			})
		})

		When("the command fails for an unrelated reason", func() {
			BeforeEach(func() {
				mockRunner = &mockCommandRunner{
					mockedOutput: []string{""},
					mockedError:  []error{fmt.Errorf("connection failed")},
				}
			})

			It("should propagate the raw error and not report RestoreDoesNotExist", func() {
				Expect(status).To(BeEmpty())
				Expect(err).To(HaveOccurred())
				Expect(fdberrors.IsRestoreDoesNotExist(err)).To(BeFalse())
			})
		})
	})
})

// getCounterValue extracts the current value of a prometheus counter for specific labels
func getCounterValue(counter *prometheus.CounterVec, namespace, name string) float64 {
	metric := &dto.Metric{}
	Expect(counter.WithLabelValues(namespace, name).Write(metric)).To(Succeed())
	return metric.Counter.GetValue()
}
