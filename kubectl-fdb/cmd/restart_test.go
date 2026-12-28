/*
 * restart_test.go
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

package cmd

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	kubeHelper "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/kubernetes"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// hangingExecutor never gets an answer. Like the real executor before the first response, it ignores the context.
type hangingExecutor struct {
	done chan struct{}
}

func (executor hangingExecutor) Stream(options remotecommand.StreamOptions) error {
	return executor.StreamWithContext(context.Background(), options)
}

func (executor hangingExecutor) StreamWithContext(
	_ context.Context,
	_ remotecommand.StreamOptions,
) error {
	<-executor.done
	return nil
}

var _ = Describe("[plugin] restart command", func() {
	When("running the root command without args", func() {
		var outBuffer bytes.Buffer
		var errBuffer bytes.Buffer
		var inBuffer bytes.Buffer

		BeforeEach(func() {
			// We use these buffers to check the input/output
			outBuffer = bytes.Buffer{}
			errBuffer = bytes.Buffer{}
			inBuffer = bytes.Buffer{}
		})

		It("should not throw an error", func() {
			cmd := NewRootCmd(
				genericiooptions.IOStreams{In: &inBuffer, Out: &outBuffer, ErrOut: &errBuffer},
				&MockVersionChecker{},
			)

			args := []string{"restart", "-c", "sample"}
			cmd.SetArgs(args)
			Expect(cmd.Execute()).NotTo(HaveOccurred())
		})

		It("should not print the help if all processes are selected", func() {
			cmd := NewRootCmd(
				genericiooptions.IOStreams{In: &inBuffer, Out: &outBuffer, ErrOut: &errBuffer},
				&MockVersionChecker{},
			)

			// This server has no resources. Without it the command would ask the Kubernetes cluster of the test environment.
			server := httptest.NewServer(http.NotFoundHandler())
			DeferCleanup(server.Close)

			cmd.SetArgs([]string{
				"restart", "-c", "sample", "--all-processes", "--server", server.URL,
			})
			Expect(
				cmd.Execute(),
			).To(MatchError(ContainSubstring("could not find the requested resource")))
			Expect(outBuffer.String()).NotTo(ContainSubstring("Usage:"))
		})
	})

	When("restarting the processes of the selected Pods", func() {
		const podsPath = "/api/v1/namespaces/test-namespace/pods/"

		var outBuffer bytes.Buffer
		var requestPaths []string
		var lock sync.Mutex
		var unreachablePath string
		var hangingPath string

		// restart restarts the processes of the Pods and returns the paths of the exec requests.
		restart := func(timeout time.Duration, podNames ...string) ([]string, error) {
			cmd := newRestartCmd(genericiooptions.IOStreams{Out: &outBuffer, ErrOut: &outBuffer})
			cmd.SetContext(context.Background())
			err := restartProcesses(
				cmd,
				&rest.Config{},
				k8sClient,
				podNames,
				"test-namespace",
				timeout,
				0,
			)

			lock.Lock()
			defer lock.Unlock()

			return requestPaths, err
		}

		BeforeEach(func() {
			outBuffer = bytes.Buffer{}
			requestPaths = nil
			unreachablePath = ""
			hangingPath = ""
			done := make(chan struct{})
			DeferCleanup(func() {
				close(done)
			})

			newExecutor := kubeHelper.NewSPDYExecutor
			DeferCleanup(func() {
				kubeHelper.NewSPDYExecutor = newExecutor
			})
			kubeHelper.NewSPDYExecutor = func(
				config *rest.Config,
				method string,
				requestURL *url.URL,
			) (remotecommand.Executor, error) {
				lock.Lock()
				defer lock.Unlock()

				requestPaths = append(requestPaths, requestURL.Path)
				switch requestURL.Path {
				case unreachablePath:
					return nil, errors.New("node is not reachable")
				case hangingPath:
					return hangingExecutor{done: done}, nil
				default:
					return newExecutor(config, method, requestURL)
				}
			}
		})

		It("should execute the command in each Pod", func() {
			paths, err := restart(restartTimeout, "test-storage-1", "test-storage-2")
			Expect(err).NotTo(HaveOccurred())
			Expect(paths).To(Equal([]string{
				podsPath + "test-storage-1/exec",
				podsPath + "test-storage-2/exec",
			}))
			Expect(outBuffer.String()).To(Equal(
				"Restart process: test-storage-1\nRestart process: test-storage-2\n",
			))
		})

		It("should go on after an error and return it", func() {
			unreachablePath = podsPath + "test-storage-2/exec"
			paths, err := restart(
				restartTimeout,
				"test-storage-1",
				"test-storage-2",
				"test-storage-3",
			)
			Expect(err).To(MatchError(
				"could not restart process: test-storage-2: node is not reachable",
			))
			Expect(paths).To(Equal([]string{
				podsPath + "test-storage-1/exec",
				podsPath + "test-storage-2/exec",
				podsPath + "test-storage-3/exec",
			}))
			Expect(outBuffer.String()).To(Equal(
				"Restart process: test-storage-1\n" +
					"Restart process: test-storage-2\n" +
					"Could not restart process: test-storage-2: node is not reachable\n" +
					"Restart process: test-storage-3\n",
			))
		})

		It("should go on after the time limit of a Pod and return an error", func() {
			hangingPath = podsPath + "test-storage-1/exec"
			paths, err := restart(1*time.Second, "test-storage-1", "test-storage-2")
			Expect(err).To(MatchError(
				"could not restart process: test-storage-1: context deadline exceeded",
			))
			Expect(paths).To(Equal([]string{
				podsPath + "test-storage-1/exec",
				podsPath + "test-storage-2/exec",
			}))
		})
	})

	When("selecting all processes", func() {
		var errBuffer bytes.Buffer

		selectPods := func(args ...string) (map[*fdbv1beta2.FoundationDBCluster][]string, error) {
			streams := genericiooptions.IOStreams{
				In:     &bytes.Buffer{},
				Out:    &bytes.Buffer{},
				ErrOut: &errBuffer,
			}
			cmd := newRestartCmd(streams)
			Expect(cmd.ParseFlags(append(args, "--all-processes"))).To(Succeed())
			o := newFDBOptions(streams)
			o.configFlags.Namespace = &namespace
			opts, err := getProcessSelectionOptsFromFlags(cmd, o, cmd.Flags().Args())
			Expect(err).NotTo(HaveOccurred())

			return getPodNamesByCluster(cmd, k8sClient, opts)
		}

		JustBeforeEach(func() {
			errBuffer = bytes.Buffer{}
			Expect(createPods(clusterName, namespace)).To(Succeed())
			secondCluster = generateClusterStruct(secondClusterName, namespace)
			Expect(k8sClient.Create(context.Background(), secondCluster)).To(Succeed())
			Expect(createPods(secondClusterName, namespace)).To(Succeed())
		})

		DescribeTable("should only accept the flag with a cluster and without another selection",
			func(args []string, expectedPods []string, expectedError string) {
				podsByCluster, err := selectPods(args...)
				if expectedError != "" {
					Expect(err).To(MatchError(ContainSubstring(expectedError)))
					return
				}
				Expect(err).NotTo(HaveOccurred())
				Expect(podsByCluster).To(HaveLen(1))
				for selectedCluster, pods := range podsByCluster {
					Expect(selectedCluster.Name).To(Equal(clusterName))
					Expect(pods).To(ConsistOf(expectedPods))
				}
			},
			Entry("with a cluster",
				[]string{"-c", "test"},
				[]string{"test-storage-1", "test-storage-2", "test-stateless-3"},
				"",
			),
			Entry("without a cluster",
				[]string{},
				nil,
				"Please specify a cluster",
			),
			Entry("with the name of a Pod",
				[]string{"-c", "test", "test-storage-1"},
				nil,
				"selection of all processes is incompatible",
			),
			Entry("with a process class",
				[]string{"-c", "test", "--process-class", "storage"},
				nil,
				"selection of all processes is incompatible",
			),
			Entry("with a condition",
				[]string{"-c", "test", "--process-condition", "MissingProcesses"},
				nil,
				"selection of all processes is incompatible",
			),
			Entry("with labels",
				[]string{
					"-c", "test",
					"--match-labels", "foundationdb.org/fdb-process-class=storage",
				},
				nil,
				"selection of all processes is incompatible",
			),
		)

		It("should leave out a Pod that is not running", func() {
			pod := &corev1.Pod{}
			podKey := client.ObjectKey{Namespace: namespace, Name: "test-storage-1"}
			Expect(k8sClient.Get(context.Background(), podKey, pod)).To(Succeed())
			pod.Status.Phase = corev1.PodPending
			Expect(k8sClient.Status().Update(context.Background(), pod)).To(Succeed())

			podsByCluster, err := selectPods("-c", clusterName)
			Expect(err).NotTo(HaveOccurred())
			Expect(podsByCluster).To(HaveLen(1))
			for _, pods := range podsByCluster {
				Expect(pods).To(ConsistOf("test-storage-2", "test-stateless-3"))
			}
			Expect(errBuffer.String()).To(Equal(
				"Skipping Pod: test-storage-1, Pod is not running, current phase: Pending\n",
			))
		})
	})
})
