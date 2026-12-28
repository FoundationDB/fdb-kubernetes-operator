/*
 * restart.go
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
	"context"
	"errors"
	"fmt"
	"time"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	kubeHelper "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/kubernetes"
	"github.com/spf13/cobra"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// restartTimeout is the time limit for the restart of the processes in a single Pod.
const restartTimeout = 1 * time.Minute

func newRestartCmd(streams genericiooptions.IOStreams) *cobra.Command {
	o := newFDBOptions(streams)

	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restarts process(es) in a given FDB cluster.",
		Long:  "Restarts process(es) in a given FDB cluster.",
		RunE: func(cmd *cobra.Command, args []string) error {
			wait, err := cmd.Root().Flags().GetBool("wait")
			if err != nil {
				return err
			}
			sleep, err := cmd.Root().Flags().GetUint16("sleep")
			if err != nil {
				return err
			}
			processGroupSelectionOpts, err := getProcessSelectionOptsFromFlags(cmd, o, args)
			if err != nil {
				return err
			}
			if len(args) == 0 && !processGroupSelectionOpts.allProcesses &&
				len(processGroupSelectionOpts.conditions) == 0 &&
				len(processGroupSelectionOpts.matchLabels) == 0 &&
				processGroupSelectionOpts.processClass == "" {
				return cmd.Help()
			}

			config, err := o.configFlags.ToRESTConfig()
			if err != nil {
				return err
			}

			kubeClient, err := getKubeClient(cmd.Context(), o)
			if err != nil {
				return err
			}

			podsByCluster, err := getPodNamesByCluster(cmd, kubeClient, processGroupSelectionOpts)
			if err != nil {
				return err
			}
			var errs []error
			for cluster, podNames := range podsByCluster {
				if wait && !confirmAction(fmt.Sprintf(
					"Restart %v in cluster %s/%s",
					podNames,
					processGroupSelectionOpts.namespace,
					cluster.Name,
				)) {
					errs = append(errs, errors.New("user aborted the restart"))
					break
				}

				errs = append(errs, restartProcesses(
					cmd,
					config,
					kubeClient,
					podNames,
					processGroupSelectionOpts.namespace,
					restartTimeout,
					sleep,
				))
			}

			return errors.Join(errs...)
		},
		Example: `
# Restart processes for a cluster in the current namespace
kubectl fdb restart -c cluster pod-1 pod-2

# Restart processes for a cluster in the namespace default
kubectl fdb -n default restart -c cluster pod-1 pod-2

# Restart processes for a cluster in the namespace default
kubectl fdb -n default restart pod-1-cluster-A pod-2-cluster-B -l your-cluster-label

# Restart all processes for a cluster
kubectl fdb restart -c cluster --all-processes

# Restart all processes for a cluster that have the given condition
kubectl fdb restart -c cluster --process-condition=MissingProcesses

See help for even more process group selection options, such as by processClass, and processGroupID!
`,
	}
	addProcessSelectionFlags(cmd)
	cmd.Flags().Bool("all-processes", false, "restart all processes of the provided cluster. "+
		"It is incompatible with Pod names and the other options that select process groups.")
	cmd.SetOut(o.Out)
	cmd.SetErr(o.ErrOut)
	cmd.SetIn(o.In)

	o.configFlags.AddFlags(cmd.Flags())

	return cmd
}

func convertConditions(inputConditions []string) ([]fdbv1beta2.ProcessGroupConditionType, error) {
	res := make([]fdbv1beta2.ProcessGroupConditionType, 0, len(inputConditions))

	for _, inputCondition := range inputConditions {
		cond, err := fdbv1beta2.GetProcessGroupConditionType(inputCondition)
		if err != nil {
			return res, err
		}

		res = append(res, cond)
	}

	return res, nil
}

// restartProcesses restarts the processes of all provided Pods. An error in one Pod, e.g. because its node is not
// reachable, doesn't stop the restart of the others.
func restartProcesses(
	cmd *cobra.Command,
	restConfig *rest.Config,
	kubeClient client.Client,
	podNames []string,
	namespace string,
	timeout time.Duration,
	sleep uint16,
) error {
	var errs []error
	for _, pod := range podNames {
		cmd.Printf("Restart process: %s\n", pod)
		err := restartProcess(cmd.Context(), restConfig, kubeClient, namespace, pod, timeout)
		if err != nil {
			// The returned error is only printed after the last Pod, and the restart of the others can take a while.
			cmd.PrintErrf("Could not restart process: %s: %v\n", pod, err)
			errs = append(errs, fmt.Errorf("could not restart process: %s: %w", pod, err))
		}
		time.Sleep(time.Duration(sleep) * time.Second)
	}

	return errors.Join(errs...)
}

// restartProcess restarts the processes of a single Pod and returns an error if this takes longer than the timeout. The
// request is not ended in that case, so the processes of the Pod can still be restarted later.
func restartProcess(
	ctx context.Context,
	restConfig *rest.Config,
	kubeClient client.Client,
	namespace string,
	pod string,
	timeout time.Duration,
) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// The client doesn't check the context while it waits for the first response of the API server, so it is checked here.
	result := make(chan error, 1)
	go func() {
		_, _, err := kubeHelper.ExecuteCommand(
			ctx,
			kubeClient,
			restConfig,
			namespace,
			pod,
			fdbv1beta2.MainContainerName,
			"pkill fdbserver || true",
			false,
		)
		result <- err
	}()

	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
