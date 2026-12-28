/*
 * fix_coordinator_ips.go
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
	"fmt"
	"log"
	"net"
	"slices"
	"strings"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	kubeHelper "github.com/FoundationDB/fdb-kubernetes-operator/v2/internal/kubernetes"
	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func newFixCoordinatorIPsCmd(streams genericiooptions.IOStreams) *cobra.Command {
	o := newFDBOptions(streams)

	cmd := &cobra.Command{
		Use:   "fix-coordinator-ips",
		Short: "Update the coordinator IPs in the cluster file",
		Long:  "Update the coordinator IPs in the cluster file",
		RunE: func(cmd *cobra.Command, _ []string) error {
			clusterName, err := cmd.Flags().GetString("fdb-cluster")
			if err != nil {
				return err
			}

			dryRun, err := cmd.Flags().GetBool("dry-run")
			if err != nil {
				return err
			}

			kubeClient, err := getKubeClient(cmd.Context(), o)
			if err != nil {
				return err
			}

			namespace, err := getNamespace(*o.configFlags.Namespace)
			if err != nil {
				return err
			}

			cluster, err := loadCluster(kubeClient, namespace, clusterName)
			if err != nil {
				return err
			}

			config, err := o.configFlags.ToRESTConfig()
			if err != nil {
				return err
			}

			return runFixCoordinatorIPs(cmd, kubeClient, cluster, config, dryRun)
		},
		Example: `
  # Update the coordinator IPs for the cluster
  kubectl fdb fix-coordinator-ips -c cluster
  `,
	}

	cmd.Flags().StringP("fdb-cluster", "c", "", "update the provided cluster.")
	err := cmd.MarkFlagRequired("fdb-cluster")
	cmd.Flags().Bool("dry-run", false, "Print the new connection string without updating it")
	if err != nil {
		log.Fatal(err)
	}
	cmd.SetOut(o.Out)
	cmd.SetErr(o.ErrOut)
	cmd.SetIn(o.In)

	o.configFlags.AddFlags(cmd.Flags())

	return cmd
}

// findProcessGroup returns the process group that has the address of a coordinator, or nil. A Pod can get an address that
// another Pod had before, so more than one process group can have it. The addresses of a process group are ordered from the
// oldest to the newest. The one in the connection string is the first: the operator adds a new address behind it while the
// database is unavailable, and setAddresses takes the older ones away. Only a process group that is marked for removal keeps
// them all. An error is returned if that doesn't tell the process groups apart.
func findProcessGroup(
	processGroups []*fdbv1beta2.ProcessGroupStatus,
	address string,
) (*fdbv1beta2.ProcessGroupStatus, error) {
	var found []*fdbv1beta2.ProcessGroupStatus
	for _, processGroup := range processGroups {
		if slices.Contains(processGroup.Addresses, address) {
			found = append(found, processGroup)
		}
	}

	if len(found) == 0 {
		return nil, nil
	}

	if len(found) == 1 {
		return found[0], nil
	}

	var foundFirst []*fdbv1beta2.ProcessGroupStatus
	var markedForRemoval bool
	processGroupIDs := make([]string, 0, len(found))
	for _, processGroup := range found {
		processGroupIDs = append(processGroupIDs, string(processGroup.ProcessGroupID))
		markedForRemoval = markedForRemoval || processGroup.IsMarkedForRemoval()
		if processGroup.Addresses[0] == address {
			foundFirst = append(foundFirst, processGroup)
		}
	}

	if len(foundFirst) == 1 && !markedForRemoval {
		return foundFirst[0], nil
	}

	return nil, fmt.Errorf(
		"the coordinator address %s belongs to more than one process group: %s, the connection string will not be updated. Remove the address in the status of the cluster (kubectl edit --subresource=status) from the process groups that don't have this coordinator, then run the command again",
		address,
		strings.Join(processGroupIDs, ", "),
	)
}

// setAddresses sets the addresses of the process group of a coordinator to the ones for the connection string, and takes them
// away from the other process groups. Otherwise the next run couldn't tell which of them has the coordinator.
func setAddresses(
	cluster *fdbv1beta2.FoundationDBCluster,
	pods map[string]*corev1.Pod,
	coordinator *fdbv1beta2.ProcessGroupStatus,
	addresses []string,
) {
	isPresent := func(address string) bool {
		return slices.Contains(addresses, address)
	}

	coordinator.Addresses = slices.DeleteFunc(coordinator.Addresses, isPresent)
	coordinator.AddAddresses(addresses, coordinator.IsMarkedForRemoval())

	for _, processGroup := range cluster.Status.ProcessGroups {
		// A process group that is marked for removal needs its old addresses for the exclusion.
		if processGroup == coordinator || processGroup.IsMarkedForRemoval() ||
			!slices.ContainsFunc(processGroup.Addresses, isPresent) {
			continue
		}

		remaining := slices.DeleteFunc(slices.Clone(processGroup.Addresses), isPresent)
		if len(remaining) == 0 {
			// A Pod without an address has an empty one.
			remaining = slices.DeleteFunc(
				internal.GetPublicIPsForPod(pods[processGroup.GetPodName(cluster)], logr.Discard()),
				func(address string) bool { return address == "" },
			)
		}

		// The operator can replace a process group without an address, and then it doesn't exclude the process. So the old
		// address stays if there is no other one.
		if len(remaining) > 0 {
			processGroup.Addresses = remaining
		}
	}
}

// checkForSharedAddress returns an error if two coordinators would get the same address, unless they are two processes of one Pod.
// Those have the same process group, or the same address if no process group has it, and different ports. Different ports alone
// are not enough: each process of a Pod has its own, and the coordinator of another Pod can have any of them.
func checkForSharedAddress(
	oldCoordinators []string,
	newCoordinators []string,
	processGroups map[string]*fdbv1beta2.ProcessGroupStatus,
) error {
	oldAddresses := make([]string, len(oldCoordinators))
	newAddresses := make([]fdbv1beta2.ProcessAddress, len(newCoordinators))
	describe := func(index int) string {
		processGroup, ok := processGroups[oldAddresses[index]]
		if !ok {
			return oldCoordinators[index] + " of an unknown process group"
		}

		return fmt.Sprintf("%s of %s", oldCoordinators[index], processGroup.ProcessGroupID)
	}

	for index := range newCoordinators {
		oldAddress, err := fdbv1beta2.ParseProcessAddress(oldCoordinators[index])
		if err != nil {
			return err
		}

		newAddress, err := fdbv1beta2.ParseProcessAddress(newCoordinators[index])
		if err != nil {
			return err
		}

		oldAddresses[index] = oldAddress.MachineAddress()
		newAddresses[index] = newAddress
		processGroup, hasProcessGroup := processGroups[oldAddresses[index]]
		for otherIndex, otherAddress := range newAddresses[:index] {
			if otherAddress.MachineAddress() != newAddress.MachineAddress() {
				continue
			}

			samePod := oldAddresses[otherIndex] == oldAddresses[index]
			if hasProcessGroup {
				samePod = processGroups[oldAddresses[otherIndex]] == processGroup
			}

			if samePod && otherAddress.Port != newAddress.Port {
				continue
			}

			return fmt.Errorf(
				"the coordinators %s and %s would get the same address %s, the connection string will not be updated",
				describe(otherIndex),
				describe(index),
				newAddress.MachineAddress(),
			)
		}
	}

	return nil
}

// updateIPsInConnectionString updates the connection string in the cluster
// status by replacing old coordinator IPs with the latest IPs.
func updateIPsInConnectionString(
	cmd *cobra.Command,
	cluster *fdbv1beta2.FoundationDBCluster,
	kubeClient client.Client,
) error {
	connectionString, err := fdbv1beta2.ParseConnectionString(cluster.Status.ConnectionString)
	if err != nil {
		return err
	}

	// Fetch the associated process group from the coordinator address.
	coordinatorProcessGroup := map[string]*fdbv1beta2.ProcessGroupStatus{}
	for _, coordinator := range connectionString.Coordinators {
		coordinatorAddress, err := fdbv1beta2.ParseProcessAddress(coordinator)
		if err != nil {
			return err
		}

		processGroup, err := findProcessGroup(
			cluster.Status.ProcessGroups,
			coordinatorAddress.IPAddress.String(),
		)
		if err != nil {
			return err
		}
		if processGroup == nil {
			continue
		}

		coordinatorProcessGroup[coordinatorAddress.MachineAddress()] = processGroup
		cmd.Println(
			coordinatorAddress.MachineAddress(),
			"is associated with process group:",
			processGroup.ProcessGroupID,
		)
	}

	// All Pods are read at once and before the first change, so a failed read isn't taken for a missing Pod.
	podList, err := getPodsForCluster(cmd.Context(), kubeClient, cluster)
	if err != nil {
		return err
	}

	pods := make(map[string]*corev1.Pod, len(podList.Items))
	for index := range podList.Items {
		pods[podList.Items[index].Name] = &podList.Items[index]
	}

	// Update the new coordinators
	newCoordinators := make([]string, len(connectionString.Coordinators))
	for coordinatorIndex, coordinator := range connectionString.Coordinators {
		coordinatorAddress, err := fdbv1beta2.ParseProcessAddress(coordinator)
		if err != nil {
			return err
		}

		processGroup, ok := coordinatorProcessGroup[coordinatorAddress.MachineAddress()]
		if !ok {
			// Keep the old address if the coordinator process group is missing.
			newCoordinators[coordinatorIndex] = coordinatorAddress.String()
			cmd.Println(
				"ProcessGroup for",
				coordinatorAddress.MachineAddress(),
				"is missing in the FoundationDBCluster status, coordinator address will not be updated",
			)
			continue
		}

		// Fetch the IP address from the running Pod, if the Pod doesn't exist or is not running, we fall back to the process group address.
		pod, ok := pods[processGroup.GetPodName(cluster)]
		if !ok || len(pod.Status.PodIPs) == 0 {
			cmd.Println(
				"Pod for process group",
				processGroup.ProcessGroupID,
				"not found will try to read information from FoundationDBCluster status",
			)
			latestAddress := processGroup.Addresses[len(processGroup.Addresses)-1]
			hasLatestAddress := func(otherPod corev1.Pod) bool {
				return slices.Contains(otherPod.Status.PodIPs, corev1.PodIP{IP: latestAddress})
			}
			if slices.ContainsFunc(podList.Items, hasLatestAddress) {
				// The process at that address is not the coordinator, and its process group needs the address.
				newCoordinators[coordinatorIndex] = coordinatorAddress.String()
				cmd.Println(
					"Another Pod has the address",
					latestAddress,
					"now, coordinator address will not be updated",
				)
				continue
			}

			coordinatorAddress.IPAddress = net.ParseIP(latestAddress)
			setAddresses(cluster, pods, processGroup, []string{latestAddress})
		} else { // Update the Coordinator address from the running Pod information.
			// Logs are discarded right now until we implement a log.Logger in the plugin.
			publicIPs := internal.GetPublicIPsForPod(pod, logr.Discard())
			if len(publicIPs) == 0 {
				// Keep the old address if the Pod has no address of its IP family.
				newCoordinators[coordinatorIndex] = coordinatorAddress.String()
				cmd.Println(
					"Couldn't find addresses for Pod",
					pod.Name,
					"coordinator address will not be updated",
				)
				continue
			}

			cmd.Println(
				"Update the coordinator address for",
				coordinatorAddress.IPAddress.String(),
				"to new IP address:",
				publicIPs[0],
			)
			coordinatorAddress.IPAddress = net.ParseIP(publicIPs[0])
			// The operator updates the addresses only with a cluster status, so without this a second run would not find the
			// process group if the Pod gets another address before the database is back.
			setAddresses(cluster, pods, processGroup, publicIPs)
		}

		newCoordinators[coordinatorIndex] = coordinatorAddress.String()

		if newCoordinators[coordinatorIndex] == "" {
			cmd.Println("Could not find process for coordinator IP", coordinator)
			newCoordinators[coordinatorIndex] = coordinator
		}
	}

	err = checkForSharedAddress(
		connectionString.Coordinators,
		newCoordinators,
		coordinatorProcessGroup,
	)
	if err != nil {
		return err
	}

	connectionString.Coordinators = newCoordinators
	cluster.Status.ConnectionString = connectionString.String()

	return nil
}

func runFixCoordinatorIPs(
	cmd *cobra.Command,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	config *rest.Config,
	dryRun bool,
) error {
	cmd.Println("Current connection string:", cluster.Status.ConnectionString)
	// The patch contains all process groups. The lock makes sure that it doesn't revert an update of the operator.
	patch := client.MergeFromWithOptions(
		cluster.DeepCopy(),
		client.MergeFromWithOptimisticLock{},
	)
	err := updateIPsInConnectionString(cmd, cluster, kubeClient)
	if err != nil {
		return err
	}

	cmd.Println("New connection string:", cluster.Status.ConnectionString)
	pods, err := getRunningPodsForCluster(cmd.Context(), kubeClient, cluster)
	if err != nil {
		return err
	}

	if !dryRun {
		// Update the status before the processes are restarted, the operator can update the cluster in that time. The response
		// is written into a copy, as the normalized spec is used for the ConfigMap.
		err = kubeClient.Status().Patch(cmd.Context(), cluster.DeepCopy(), patch)
		if err != nil {
			return err
		}
	}

	command := fmt.Sprintf(
		"echo %s > /var/fdb/data/fdb.cluster && pkill fdbserver",
		cluster.Status.ConnectionString,
	)
	for _, pod := range pods.Items {
		if dryRun {
			log.Println("update command:", command, "on Pod:", pod.Name)
			continue
		}

		targetPod := pod
		_, stderr, cmdErr := kubeHelper.ExecuteCommandOnPod(
			cmd.Context(),
			kubeClient,
			config,
			&targetPod,
			fdbv1beta2.MainContainerName,
			command,
			false,
		)

		if cmdErr != nil {
			log.Println(stderr)
		}
	}

	if !dryRun {
		// Update the ConfigMap to sync the new connection string.
		newConfigMap, err := internal.GetConfigMap(cluster)
		if err != nil {
			cmd.Println(err.Error())
		}

		kubeErr := kubeClient.Update(cmd.Context(), newConfigMap)
		if kubeErr != nil {
			cmd.Print(kubeErr.Error())
		}
	}

	return nil
}
