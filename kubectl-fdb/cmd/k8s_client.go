/*
 * k8s_client.go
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
	"io"
	"math/rand/v2"
	"strings"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	applyfdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2/applyconfiguration/api/v1beta2"
	"github.com/FoundationDB/fdb-kubernetes-operator/v2/internal"
	"k8s.io/client-go/rest"

	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func getKubeClient(ctx context.Context, o *fdbBOptions) (client.Client, error) {
	config, err := o.configFlags.ToRESTConfig()
	if err != nil {
		return nil, err
	}

	namespace, err := getNamespace(*o.configFlags.Namespace)
	if err != nil {
		return nil, err
	}

	return setupKubeClient(ctx, config, namespace)
}

func setupKubeClient(
	ctx context.Context,
	config *rest.Config,
	namespace string,
) (client.Client, error) {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(fdbv1beta2.AddToScheme(scheme))

	// Don't print out any log messages from client-go.
	klog.SetLogger(logr.Discard())

	internalCache, err := cache.New(config, cache.Options{
		Scheme: scheme,
		// Mapper: internalClient.RESTMapper(),
		DefaultNamespaces: map[string]cache.Config{
			namespace: {},
		},
	})
	if err != nil {
		return nil, err
	}

	// Setup index field to allow access to the node name more efficiently. The indexer must be created before the
	// informer is started.
	err = internalCache.IndexField(
		ctx,
		&corev1.Pod{},
		"spec.nodeName",
		func(object client.Object) []string {
			return []string{object.(*corev1.Pod).Spec.NodeName}
		},
	)

	if err != nil {
		return nil, err
	}

	// Setup index field to allow access to the status phase of a Pod more efficiently. The indexer must be created before the
	// informer is started.
	err = internalCache.IndexField(
		ctx,
		&corev1.Pod{},
		"status.phase",
		func(object client.Object) []string {
			return []string{string(object.(*corev1.Pod).Status.Phase)}
		},
	)

	if err != nil {
		return nil, err
	}

	// Setup index field to allow access to the involvedObject.kind more efficiently. The indexer must be created before the
	// informer is started.
	err = internalCache.IndexField(
		ctx,
		&corev1.Event{},
		"involvedObject.kind",
		func(object client.Object) []string {
			return []string{object.(*corev1.Event).InvolvedObject.Kind}
		},
	)

	if err != nil {
		return nil, err
	}

	// Setup index field to allow access to the involvedObject.name more efficiently. The indexer must be created before the
	// informer is started.
	err = internalCache.IndexField(
		ctx,
		&corev1.Event{},
		"involvedObject.name",
		func(object client.Object) []string {
			return []string{object.(*corev1.Event).InvolvedObject.Name}
		},
	)

	if err != nil {
		return nil, err
	}

	// Make sure the internal cache is started.
	go func() {
		_ = internalCache.Start(ctx)
	}()

	internalCache.WaitForCacheSync(ctx)

	return client.NewWithWatch(config, client.Options{
		Scheme: scheme,
		Cache: &client.CacheOptions{
			Reader:       internalCache,
			Unstructured: false,
		},
	})
}

func getNamespace(namespace string) (string, error) {
	if namespace != "" {
		return namespace, nil
	}

	clientCfg, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return "", err
	}

	if ctx, ok := clientCfg.Contexts[clientCfg.CurrentContext]; ok {
		if ctx.Namespace != "" {
			return ctx.Namespace, nil
		}
	}

	return "default", nil
}

func getOperator(
	kubeClient client.Client,
	operatorName string,
	namespace string,
) (*appsv1.Deployment, error) {
	operator := &appsv1.Deployment{}
	err := kubeClient.Get(
		context.Background(),
		client.ObjectKey{Namespace: namespace, Name: operatorName},
		operator,
	)
	return operator, err
}

func loadCluster(
	kubeClient client.Client,
	namespace string,
	clusterName string,
) (*fdbv1beta2.FoundationDBCluster, error) {
	cluster := &fdbv1beta2.FoundationDBCluster{}
	err := kubeClient.Get(
		context.Background(),
		types.NamespacedName{Namespace: namespace, Name: clusterName},
		cluster,
	)
	if err != nil {
		return nil, err
	}
	err = internal.NormalizeClusterSpec(cluster, internal.DeprecationOptions{})
	if err != nil {
		return nil, err
	}

	return cluster, err
}

func getNodes(kubeClient client.Client, nodeSelector map[string]string) ([]string, error) {
	var nodesList corev1.NodeList
	err := kubeClient.List(context.Background(), &nodesList, client.MatchingLabels(nodeSelector))
	if err != nil {
		return []string{}, err
	}

	nodes := make([]string, 0, len(nodesList.Items))

	for _, node := range nodesList.Items {
		nodes = append(nodes, node.Name)
	}

	return nodes, nil
}

func getPodsForCluster(
	ctx context.Context,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
) (*corev1.PodList, error) {
	var podList corev1.PodList
	err := kubeClient.List(
		ctx,
		&podList,
		client.MatchingLabels(cluster.GetMatchLabels()),
		client.InNamespace(cluster.GetNamespace()))

	return &podList, err
}

func getRunningPodsForCluster(
	ctx context.Context,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
) (*corev1.PodList, error) {
	var podList corev1.PodList
	err := kubeClient.List(
		ctx,
		&podList,
		client.MatchingLabels(cluster.GetMatchLabels()),
		client.InNamespace(cluster.GetNamespace()),
		client.MatchingFields{"status.phase": "Running"})

	return &podList, err
}

func getAllPodsFromClusterWithCondition(
	ctx context.Context,
	stdErr io.Writer,
	kubeClient client.Client,
	clusterName string,
	namespace string,
	conditions []fdbv1beta2.ProcessGroupConditionType,
) ([]string, error) {
	cluster, err := loadCluster(kubeClient, namespace, clusterName)
	if err != nil {
		return []string{}, err
	}

	processesSet := make(map[fdbv1beta2.ProcessGroupID]bool)

	for _, condition := range conditions {
		for _, process := range fdbv1beta2.FilterByCondition(cluster.Status.ProcessGroups, condition, true) {
			if _, ok := processesSet[process]; ok {
				continue
			}

			processesSet[process] = true
		}
	}

	podNames := make([]string, 0, len(processesSet))
	pods, err := getPodsForCluster(ctx, kubeClient, cluster)
	if err != nil {
		return podNames, err
	}

	podMap := make(map[string]corev1.Pod)
	for _, pod := range pods.Items {
		podMap[pod.Labels[cluster.GetProcessGroupIDLabel()]] = pod
	}

	for process := range processesSet {
		if _, ok := podMap[string(process)]; !ok {
			_, _ = fmt.Fprintf(
				stdErr,
				"Skipping Process Group: %s, because it does not have a corresponding Pod.\n",
				process,
			)
			continue
		}
		pod := podMap[string(process)]

		if pod.Labels[cluster.GetProcessGroupIDLabel()] != string(process) {
			continue
		}
		if pod.Status.Phase != corev1.PodRunning {
			_, _ = fmt.Fprintf(
				stdErr,
				"Skipping Process Group: %s, Pod is not running, current phase: %s\n",
				process,
				pod.Status.Phase,
			)
			continue
		}

		podNames = append(podNames, pod.Name)
	}

	return podNames, nil
}

// getProcessGroupIDsFromPodName returns the process group IDs based on the cluster configuration.
func getProcessGroupIDsFromPodName(
	out io.Writer,
	cluster *fdbv1beta2.FoundationDBCluster,
	podNames []string,
) ([]fdbv1beta2.ProcessGroupID, error) {
	processGroupIDs := make([]fdbv1beta2.ProcessGroupID, 0, len(podNames))
	currentProcessGroups := map[fdbv1beta2.ProcessGroupID]fdbv1beta2.None{}
	for _, processGroup := range cluster.Status.ProcessGroups {
		currentProcessGroups[processGroup.ProcessGroupID] = fdbv1beta2.None{}
	}

	for _, podName := range podNames {
		if podName == "" {
			continue
		}

		if !strings.HasPrefix(podName, cluster.Name) {
			return nil, fmt.Errorf(
				"cluster name %s is not set as prefix for Pod name %s, please ensure the specified Pod is part of the cluster",
				cluster.Name,
				podName,
			)
		}

		processGroupID := internal.GetProcessGroupIDFromPodName(cluster, podName)
		_, ok := currentProcessGroups[processGroupID]
		if !ok {
			_, _ = fmt.Fprintf(
				out,
				"Process Group: %s is not part of the cluster, will be ignored",
				processGroupID,
			)
			continue
		}

		processGroupIDs = append(processGroupIDs, processGroupID)
	}

	return processGroupIDs, nil
}

// getPodsWithProcessClass returns a list of pod names in the given cluster which are of the given processClass
func getPodsWithProcessClass(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass string,
) []string {
	matchingPodNames := []string{}
	for _, processGroupStatus := range cluster.Status.ProcessGroups {
		if processGroupStatus.ProcessClass != fdbv1beta2.ProcessClass(processClass) {
			continue
		}
		// GetPodName can out-of-bounds index if the podName does not contain the processClass as expected.
		matchingPodNames = append(matchingPodNames, processGroupStatus.GetPodName(cluster))
	}
	return matchingPodNames
}

// getPodListMatchingLabels returns a *corev1.PodList matching the given label selector map
func getPodListMatchingLabels(
	kubeClient client.Client,
	namespace string,
	matchLabels map[string]string,
) (*corev1.PodList, error) {
	pods := &corev1.PodList{}
	selector := labels.NewSelector()

	for key, value := range matchLabels {
		requirement, err := labels.NewRequirement(key, selection.Equals, []string{value})
		if err != nil {
			return nil, err
		}
		selector = selector.Add(*requirement)
	}

	err := kubeClient.List(context.Background(), pods,
		client.InNamespace(namespace),
		client.MatchingLabelsSelector{Selector: selector},
	)
	if err != nil {
		return nil, err
	}

	return pods, nil
}

// getPodsMatchingLabels returns a list of pods in the given cluster which have the matching labels and are in the
// provided cluster
func getPodsMatchingLabels(
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	namespace string,
	matchLabels map[string]string,
) ([]string, error) {
	matchingPodNames := []string{}

	// add the labels to match the specified cluster
	for label, clusterValue := range cluster.GetMatchLabels() {
		if specifiedValue, ok := matchLabels[label]; ok && specifiedValue != clusterValue {
			return nil, fmt.Errorf(
				"value for label %s is incompatible with labels for the specified cluster %s",
				label,
				cluster.Name,
			)
		}
		matchLabels[label] = clusterValue
	}
	pods, err := getPodListMatchingLabels(kubeClient, namespace, matchLabels)
	if err != nil {
		return nil, err
	}

	for _, pod := range pods.Items {
		matchingPodNames = append(matchingPodNames, pod.Name)
	}

	return matchingPodNames, nil
}

// fetchProcessGroupsCrossCluster fetches the list of process groups matching the given podNames and returns the
// processGroupIDs mapped by clusterName matching the given clusterLabel.
func fetchProcessGroupsCrossCluster(
	kubeClient client.Client,
	namespace string,
	clusterLabel string,
	podNames ...string,
) (map[*fdbv1beta2.FoundationDBCluster][]fdbv1beta2.ProcessGroupID, error) {
	var pod corev1.Pod
	podsByClusterName := map[string][]string{} // start with grouping by cluster-label values and load clusters later
	for _, podName := range podNames {
		err := kubeClient.Get(
			context.Background(),
			client.ObjectKey{Name: podName, Namespace: namespace},
			&pod,
		)
		if err != nil {
			if k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("could not get pod: %s/%s", namespace, podName)
			}
			return nil, err
		}
		clusterName, ok := pod.Labels[clusterLabel]
		if !ok {
			return nil, fmt.Errorf(
				"no cluster-label '%s' found for pod '%s'",
				clusterLabel,
				podName,
			)
		}
		podsByClusterName[clusterName] = append(podsByClusterName[clusterName], podName)
	}
	// using the clusterName:podNames map, get a *FoundationDBCluster:progressGroupIDs map
	processGroupsByCluster := map[*fdbv1beta2.FoundationDBCluster][]fdbv1beta2.ProcessGroupID{}
	for clusterName, pods := range podsByClusterName {
		cluster, err := loadCluster(kubeClient, namespace, clusterName)
		if err != nil {
			if k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("could not get cluster: %s/%s", namespace, clusterName)
			}
			return nil, err
		}
		for _, podName := range pods {
			processGroupsByCluster[cluster] = append(
				processGroupsByCluster[cluster],
				internal.GetProcessGroupIDFromPodName(cluster, podName),
			)
		}
	}
	return processGroupsByCluster, nil
}

// fetchPodNamesCrossCluster fetches the given podNames and returns them mapped by clusterName from the given clusterLabel.
func fetchPodNamesCrossCluster(
	kubeClient client.Client,
	namespace string,
	clusterLabel string,
	podNames ...string,
) (map[*fdbv1beta2.FoundationDBCluster][]string, error) {
	var pod corev1.Pod
	podsByClusterName := map[string][]string{} // start with grouping by cluster-label values and load clusters later
	for _, podName := range podNames {
		err := kubeClient.Get(
			context.Background(),
			client.ObjectKey{Name: podName, Namespace: namespace},
			&pod,
		)
		if err != nil {
			if k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("could not get pod: %s/%s", namespace, podName)
			}
			return nil, err
		}
		clusterName, ok := pod.Labels[clusterLabel]
		if !ok {
			return nil, fmt.Errorf(
				"no cluster-label '%s' found for pod '%s'",
				clusterLabel,
				podName,
			)
		}
		podsByClusterName[clusterName] = append(podsByClusterName[clusterName], podName)
	}
	podsByCluster := map[*fdbv1beta2.FoundationDBCluster][]string{}
	for clusterName, pods := range podsByClusterName {
		cluster, err := loadCluster(kubeClient, namespace, clusterName)
		if err != nil {
			if k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("could not get cluster: %s/%s", namespace, clusterName)
			}
			return nil, err
		}
		podsByCluster[cluster] = append(podsByCluster[cluster], pods...)
	}
	return podsByCluster, nil
}

func chooseRandomPod(pods *corev1.PodList) (*corev1.Pod, error) {
	items := pods.Items
	if len(items) == 0 {
		return nil, fmt.Errorf("no pods available")
	}

	for range 10 {
		candidate := items[rand.IntN(len(items))]
		if candidate.GetDeletionTimestamp().IsZero() {
			return new(candidate), nil
		}
	}

	return nil, fmt.Errorf("could not find a pod without a deletion timestamp after 10 tries")
}

func fetchPodsOnNode(
	kubeClient client.Client,
	clusterName string,
	namespace string,
	node string,
	clusterLabel string,
) (corev1.PodList, error) {
	var pods corev1.PodList
	var err error

	var podLabelSelector client.ListOption

	if clusterName == "" {
		podLabelSelector = client.HasLabels([]string{clusterLabel})
	} else {
		cluster, err := loadCluster(kubeClient, namespace, clusterName)
		if err != nil {
			return pods, fmt.Errorf("unable to load cluster: %s. Error: %w", clusterName, err)
		}

		podLabelSelector = client.MatchingLabels(cluster.GetMatchLabels())
	}

	err = kubeClient.List(context.Background(), &pods,
		client.InNamespace(namespace),
		podLabelSelector,
		client.MatchingFieldsSelector{
			Selector: fields.OneTermEqualSelector("spec.nodeName", node),
		})
	if err != nil {
		return pods, fmt.Errorf("unable to fetch pods. Error: %w", err)
	}

	return pods, nil
}

// getPodNamesByCluster returns a map of pod names (strings) by FDB cluster that match the criteria in the provided
// processSelectionOptions.
func getPodNamesByCluster(
	cmd *cobra.Command,
	kubeClient client.Client,
	opts processGroupSelectionOptions,
) (map[*fdbv1beta2.FoundationDBCluster][]string, error) {
	// option compatibility checks
	if opts.clusterName == "" && opts.clusterLabel == "" {
		return nil, errors.New("podNames will not be selected without cluster specification")
	}
	if opts.clusterName == "" { // cli has a default for clusterLabel
		if opts.allProcesses || opts.processClass != "" || len(opts.conditions) > 0 ||
			len(opts.matchLabels) > 0 {
			return nil, errors.New(
				"selection of pods / process groups by cluster-label (cross-cluster selection) is " +
					"incompatible with all-processes, process-class, process-condition, and match-labels options.  " +
					"Please specify a cluster",
			)
		}
	}

	if opts.allProcesses && (len(opts.ids) > 0 || opts.processClass != "" ||
		len(opts.conditions) > 0 || len(opts.matchLabels) > 0) {
		return nil, errors.New(
			"selection of all processes is incompatible with pod names and with the process-class, " +
				"process-condition, and match-labels options",
		)
	}

	if len(opts.conditions) > 0 && opts.processClass != "" {
		return nil, errors.New(
			"selection of pods / processGroups by both processClass and conditions is not supported at this time",
		)
	}
	if len(opts.ids) != 0 && (opts.processClass != "" || len(opts.conditions) > 0) {
		return nil, fmt.Errorf(
			"process identifiers were provided along with a processClass (or processConditions) and would be ignored, please only provide one or the other",
		)
	}

	// cross-cluster logic: given a list of Pod names, we can look up the FDB clusters by pod label, and work across clusters
	if opts.clusterName == "" {
		return fetchPodNamesCrossCluster(kubeClient, opts.namespace, opts.clusterLabel, opts.ids...)
	}

	// single-cluster logic
	cluster, err := loadCluster(kubeClient, opts.namespace, opts.clusterName)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil, fmt.Errorf("could not get cluster: %s/%s", opts.namespace, opts.clusterName)
		}
		return nil, err
	}
	// find the desired process groups in the single cluster
	var podNames []string
	if opts.allProcesses {
		pods, err := getPodsForCluster(cmd.Context(), kubeClient, cluster)
		if err != nil {
			return nil, err
		}
		for _, pod := range pods.Items {
			if pod.Status.Phase != corev1.PodRunning {
				cmd.PrintErrf(
					"Skipping Pod: %s, Pod is not running, current phase: %s\n",
					pod.Name,
					pod.Status.Phase,
				)
				continue
			}
			podNames = append(podNames, pod.Name)
		}
	} else if opts.processClass != "" { // match against a whole process class, ignore provided ids
		podNames = getPodsWithProcessClass(cluster, opts.processClass)
	} else if len(opts.matchLabels) > 0 {
		podNames, err = getPodsMatchingLabels(kubeClient, cluster, opts.namespace, opts.matchLabels)
		if err != nil {
			return nil, err
		}
	} else if len(opts.conditions) > 0 {
		podNames, err = getAllPodsFromClusterWithCondition(
			cmd.Context(),
			cmd.ErrOrStderr(),
			kubeClient,
			opts.clusterName,
			opts.namespace,
			opts.conditions,
		)
		if err != nil {
			return nil, err
		}
	} else {
		podNames = opts.ids
	}

	if len(podNames) == 0 {
		return nil, errors.New("found no pods meeting the selection criteria")
	}

	return map[*fdbv1beta2.FoundationDBCluster][]string{
		cluster: podNames,
	}, nil
}

// getProcessGroupsByCluster returns a map of processGroupIDs by FDB cluster that match the criteria in the provided
// processSelectionOptions.
func getProcessGroupsByCluster(
	cmd *cobra.Command,
	kubeClient client.Client,
	opts processGroupSelectionOptions,
) (map[*fdbv1beta2.FoundationDBCluster][]fdbv1beta2.ProcessGroupID, error) {
	// option compatibility checks
	if opts.clusterName == "" && opts.clusterLabel == "" && len(opts.matchLabels) == 0 {
		return nil, errors.New("processGroups will not be selected without cluster specification")
	}
	if opts.clusterName == "" { // cli has a default for clusterLabel
		if opts.processClass != "" || len(opts.conditions) > 0 {
			return nil, errors.New(
				"selection of process groups by cluster-label (cross-cluster selection) is " +
					"incompatible with process-class, process-condition, and match-labels options.  " +
					"Please specify a cluster",
			)
		}
	}
	if len(opts.conditions) > 0 && opts.processClass != "" {
		return nil, errors.New(
			"selection of processes by both processClass and conditions is not supported at this time",
		)
	}
	if len(opts.ids) != 0 && (opts.processClass != "" || len(opts.conditions) > 0) {
		return nil, fmt.Errorf(
			"process identifiers were provided along with a processClass (or processConditions) and would be ignored, please only provide one or the other",
		)
	}

	// cross-cluster logic: given a list of Pod names, we can look up the FDB clusters by pod label, and work across clusters
	if opts.clusterName == "" {
		return fetchProcessGroupsCrossCluster(
			kubeClient,
			opts.namespace,
			opts.clusterLabel,
			opts.ids...)
	}

	// single-cluster logic
	cluster, err := loadCluster(kubeClient, opts.namespace, opts.clusterName)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil, fmt.Errorf("could not get cluster: %s/%s", opts.namespace, opts.clusterName)
		}
		return nil, err
	}
	// find the desired process groups in the single cluster
	var (
		processGroupIDs []fdbv1beta2.ProcessGroupID
		podNames        []string
	)
	if opts.processClass != "" { // match against a whole process class, ignore provided ids
		podNames = getPodsWithProcessClass(cluster, opts.processClass)
	} else if len(opts.matchLabels) > 0 {
		podNames, err = getPodsMatchingLabels(kubeClient, cluster, opts.namespace, opts.matchLabels)
	} else if len(opts.conditions) > 0 {
		podNames, err = getAllPodsFromClusterWithCondition(
			cmd.Context(),
			cmd.ErrOrStderr(),
			kubeClient,
			opts.clusterName,
			opts.namespace,
			opts.conditions,
		)
	} else {
		podNames = opts.ids
	}

	if err != nil {
		return nil, err
	}
	if len(podNames) > 0 {
		processGroupIDs, err = getProcessGroupIDsFromPodName(cmd.ErrOrStderr(), cluster, podNames)
		if err != nil {
			return nil, err
		}
	}

	if len(processGroupIDs) == 0 {
		return nil, errors.New("found no processGroups meeting the selection criteria")
	}

	return map[*fdbv1beta2.FoundationDBCluster][]fdbv1beta2.ProcessGroupID{
		cluster: processGroupIDs,
	}, nil
}

func setSkipReconciliation(
	ctx context.Context,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	skip bool,
) error {
	return kubeClient.Apply(ctx,
		applyfdbv1beta2.FoundationDBCluster(cluster.Name, cluster.Namespace).
			WithSpec(applyfdbv1beta2.FoundationDBClusterSpec().
				WithSkip(skip),
			),
		client.FieldOwner("kubectl-fdb"),
		client.ForceOwnership)
}

func updateConnectionString(
	ctx context.Context,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	connectionString string,
) error {
	err := kubeClient.Status().Apply(ctx,
		applyfdbv1beta2.FoundationDBCluster(cluster.Name, cluster.Namespace).
			WithStatus(applyfdbv1beta2.FoundationDBClusterStatus().
				WithConnectionString(connectionString),
			),
		client.FieldOwner("kubectl-fdb"),
		client.ForceOwnership)
	if err != nil {
		return err
	}

	// In addition to the FoundationDBCluster also update the ConfigMap.
	cm := &corev1.ConfigMap{}
	err = kubeClient.Get(
		ctx,
		client.ObjectKey{Namespace: cluster.Namespace, Name: cluster.Name + "-config"},
		cm,
	)
	if err != nil {
		return err
	}

	cm.Data[fdbv1beta2.ClusterFileKey] = connectionString
	return kubeClient.Update(ctx, cm)
}

func updateDatabaseConfiguration(
	ctx context.Context,
	kubeClient client.Client,
	cluster *fdbv1beta2.FoundationDBCluster,
	configuration fdbv1beta2.DatabaseConfiguration,
) error {
	patch := client.MergeFrom(cluster.DeepCopy())
	cluster.Spec.DatabaseConfiguration = configuration
	// Reset the seed connecting string in this case.
	cluster.Spec.SeedConnectionString = ""
	return kubeClient.Patch(ctx, cluster, patch)
}
