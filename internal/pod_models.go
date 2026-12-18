/*
 * pod_models.go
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

package internal

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

// GetProcessGroupIDFromPodName returns the process group ID for a given Pod name.
func GetProcessGroupIDFromPodName(
	cluster *fdbv1beta2.FoundationDBCluster,
	podName string,
) fdbv1beta2.ProcessGroupID {
	tmpName := strings.ReplaceAll(podName, cluster.Name, "")[1:]

	if cluster.Spec.ProcessGroupIDPrefix != "" {
		return fdbv1beta2.ProcessGroupID(
			fmt.Sprintf("%s-%s", cluster.Spec.ProcessGroupIDPrefix, tmpName),
		)
	}

	return fdbv1beta2.ProcessGroupID(tmpName)
}

func generateServicePorts(processesPerPod int) []corev1.ServicePort {
	ports := make([]corev1.ServicePort, 0, processesPerPod*2)

	for i := 1; i <= processesPerPod; i++ {
		tlsPortName := "tls"
		nonTlSPortName := "non-tls"

		// We keep the current behaviour and only add the process number to ports for
		// processes > 1.
		if i != 1 {
			tlsPortName = fmt.Sprintf("%s-%d", tlsPortName, i)
			nonTlSPortName = fmt.Sprintf("%s-%d", nonTlSPortName, i)
		}

		ports = append(ports, corev1.ServicePort{
			Name: tlsPortName,
			Port: int32(fdbv1beta2.GetProcessPort(i, true)),
		}, corev1.ServicePort{
			Name: nonTlSPortName,
			Port: int32(fdbv1beta2.GetProcessPort(i, false)),
		})
	}

	return ports
}

// GetService builds a service for a new process group
func GetService(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (*corev1.Service, error) {
	metadata := GetObjectMetadata(
		cluster,
		nil,
		processGroup.ProcessClass,
		processGroup.ProcessGroupID,
	)
	metadata.Name = processGroup.GetPodName(cluster)
	metadata.OwnerReferences = BuildOwnerReference(cluster.TypeMeta, cluster.ObjectMeta)

	processesPerPod := 1
	if processGroup.ProcessClass == fdbv1beta2.ProcessClassStorage {
		processesPerPod = cluster.GetStorageServersPerPod()
	}

	var ipFamilies []corev1.IPFamily
	if cluster.IsPodIPFamily6() {
		ipFamilies = []corev1.IPFamily{corev1.IPv6Protocol}
	}
	return &corev1.Service{
		ObjectMeta: metadata,
		Spec: corev1.ServiceSpec{
			Type:                     corev1.ServiceTypeClusterIP,
			Ports:                    generateServicePorts(processesPerPod),
			PublishNotReadyAddresses: true,
			Selector: GetPodMatchLabels(
				cluster,
				"",
				string(processGroup.ProcessGroupID),
			),
			IPFamilies: ipFamilies,
		},
	}, nil
}

// podTemplateGenerationValue returns the value to stamp under
// fdbv1beta2.PodTemplateGenerationLabel for a process group's new pod. A
// process group being removed gets the PodTemplateGenerationRemovalValue
// sentinel so its (doomed) pod is bucketed away from any live generation and
// cannot skew the surviving cohort's topology spread; every other pod gets the
// rendered-PodSpec generation hash.
func podTemplateGenerationValue(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (string, error) {
	// ProcessGroupIsBeingRemoved (rather than processGroup.IsMarkedForRemoval)
	// so the sentinel also applies in the window after a group is listed in
	// spec.processGroupsToRemove[WithoutExclusion] but before its status
	// removal timestamp is set: with DNS in the cluster file, addPods runs
	// before updateStatus, so a pod recreated in that window would otherwise
	// get the live generation hash and never be corrected. addPods always
	// passes a cluster.Status.ProcessGroups element, so this also covers
	// status-marked groups.
	if cluster.ProcessGroupIsBeingRemoved(processGroup.ProcessGroupID) {
		return fdbv1beta2.PodTemplateGenerationRemovalValue, nil
	}

	// TODO: Compute the generation hash once per process class per reconciliation
	// to avoid rendering the same generic PodSpec for every pod in large clusters.
	return GetPodGenerationHash(cluster, processGroup.ProcessClass)
}

// GetPod builds a pod for a new process group
func GetPod(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (*corev1.Pod, error) {
	owner := BuildOwnerReference(cluster.TypeMeta, cluster.ObjectMeta)
	spec, err := GetPodSpec(cluster, processGroup)
	if err != nil {
		return nil, err
	}

	specHash, err := GetPodSpecHash(cluster, processGroup, spec)
	if err != nil {
		return nil, err
	}

	metadata := GetPodMetadata(
		cluster,
		processGroup.ProcessClass,
		processGroup.ProcessGroupID,
		specHash,
	)
	metadata.Name = processGroup.GetPodName(cluster)
	metadata.OwnerReferences = owner

	// The generation label is only stamped at pod-creation time. Reconcile
	// passes preserve the existing value via the carve-out in
	// podMetadataCorrect, so there's no need to recompute it on every
	// PodMetadataCorrect call.
	if cluster.ShouldIncludePodTemplateGenerationLabel() {
		generation, err := podTemplateGenerationValue(cluster, processGroup)
		if err != nil {
			return nil, err
		}
		if metadata.Labels == nil {
			metadata.Labels = make(map[string]string)
		}
		metadata.Labels[fdbv1beta2.PodTemplateGenerationLabel] = generation
	}

	return &corev1.Pod{
		ObjectMeta: metadata,
		Spec:       *spec,
	}, nil
}

// GetImage returns the image for container
func GetImage(
	image string,
	configs []fdbv1beta2.ImageConfig,
	versionString string,
	allowTagOverride bool,
) (string, error) {
	if image != "" {
		imageComponents := strings.Split(image, ":")
		if len(imageComponents) > 1 {
			if allowTagOverride {
				return image, nil
			}
			// If the specified image contains a tag and allowOverride is false return an error
			return "", fmt.Errorf(
				"image should not contain a tag but contains the tag \"%s\", please remove the tag",
				imageComponents[1],
			)
		}
		configs = append([]fdbv1beta2.ImageConfig{{BaseImage: image}}, configs...)
	}

	return fdbv1beta2.SelectImageConfig(configs, versionString).Image(), nil
}

// getInitContainer returns the init container based on the provided PodSpec. If useUnifiedImages is true the init container
// will be an empty container struct.
func getInitContainer(useUnifiedImages bool, podSpec *corev1.PodSpec) (*corev1.Container, error) {
	if useUnifiedImages {
		return &corev1.Container{}, nil
	}

	for index, container := range podSpec.InitContainers {
		if container.Name == fdbv1beta2.InitContainerName {
			return &podSpec.InitContainers[index], nil
		}
	}

	return nil, fmt.Errorf("could not create init container")
}

// getContainers returns the main and the sidecar container or an error if one of these is empty.
func getContainers(podSpec *corev1.PodSpec) (*corev1.Container, *corev1.Container, error) {
	var mainContainer *corev1.Container
	var sidecarContainer *corev1.Container

	for index, container := range podSpec.Containers {
		switch container.Name {
		case fdbv1beta2.MainContainerName:
			mainContainer = &podSpec.Containers[index]
		case fdbv1beta2.SidecarContainerName:
			sidecarContainer = &podSpec.Containers[index]
		}
	}

	if mainContainer == nil {
		return nil, nil, fmt.Errorf("could not create main container")
	}

	if sidecarContainer == nil {
		return nil, nil, fmt.Errorf("could not create sidecar container")
	}

	return mainContainer, sidecarContainer, nil
}

func configureContainersForUnifiedImages(
	cluster *fdbv1beta2.FoundationDBCluster,
	mainContainer *corev1.Container,
	sidecarContainer *corev1.Container,
	processGroup *fdbv1beta2.ProcessGroupStatus,
	desiredVersion string,
) error {
	mainContainer.Args = []string{
		"--input-dir", "/var/dynamic-conf",
		"--log-path", "/var/log/fdb-trace-logs/monitor.log",
	}
	var mainContainerEnv []corev1.EnvVar

	serversPerPod := cluster.GetDesiredServersPerPod(processGroup.ProcessClass)
	if serversPerPod > 1 {
		desiredServersPerPod := strconv.Itoa(serversPerPod)
		mainContainer.Args = append(mainContainer.Args, "--process-count", desiredServersPerPod)
		mainContainerEnv = append(
			mainContainerEnv,
			corev1.EnvVar{
				Name:  processGroup.ProcessClass.GetServersPerPodEnvName(),
				Value: desiredServersPerPod,
			},
		)
	}

	if UseSharedBinaryLauncher(cluster) {
		mainContainer.Args = append(
			mainContainer.Args,
			versionFileFlag, "/var/dynamic-conf/"+sharedBinaryVersionFile,
		)
	}

	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "data", MountPath: "/var/fdb/data"},
	)
	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "config-map", MountPath: "/var/dynamic-conf"},
	)
	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "shared-binaries", MountPath: "/var/fdb/shared-binaries"},
	)
	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "fdb-trace-logs", MountPath: "/var/log/fdb-trace-logs"},
	)

	mainContainerEnv = append(mainContainerEnv,
		corev1.EnvVar{Name: fdbv1beta2.EnvNamePodName, ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"},
		}},
		corev1.EnvVar{Name: fdbv1beta2.EnvNamePodNamespace, ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"},
		}},
		corev1.EnvVar{Name: fdbv1beta2.EnvNameFDBTraceLogGroup, Value: cluster.GetLogGroup()},
		corev1.EnvVar{Name: fdbv1beta2.EnvNameFDBTraceLogDirPath, Value: "/var/log/fdb-trace-logs"},
		corev1.EnvVar{Name: fdbv1beta2.EnvNameNodeName, ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"},
		}},
	)
	mainContainerEnv = append(
		mainContainerEnv,
		getEnvForMonitorConfigSubstitution(cluster, processGroup.ProcessGroupID)...)
	if cluster.DefineDNSLocalityFields() {
		mainContainerEnv = append(
			mainContainerEnv,
			corev1.EnvVar{
				Name:  fdbv1beta2.EnvNameDNSName,
				Value: GetPodDNSName(cluster, processGroup.GetPodName(cluster)),
			},
		)
	}
	extendEnv(mainContainer, mainContainerEnv...)

	sidecarImage, err := GetImage(
		sidecarContainer.Image,
		cluster.Spec.MainContainer.ImageConfigs,
		desiredVersion,
		false,
	)
	if err != nil {
		return err
	}

	sidecarContainer.Image = sidecarImage
	// The sidecar skips copying the binaries if the main container version is equal to the version of the sidecar. If the
	// main container image is pinned, the version of the main container doesn't change with the FDB version.
	mainContainerVersion := getMainContainerVersion(cluster)

	sidecarContainer.Args = []string{
		"--mode", "sidecar",
		"--output-dir", "/var/fdb/shared-binaries",
	}
	// If the binary of the sidecar must always be used, the sidecar must always copy the binaries. This is the default
	// if the flag is not set.
	if !UseSharedBinaryLauncher(cluster) {
		sidecarContainer.Args = append(
			sidecarContainer.Args,
			mainContainerVersionFlag,
			mainContainerVersion,
		)
	}
	sidecarContainer.Args = append(sidecarContainer.Args,
		"--copy-binary", "fdbserver",
		"--copy-binary", "fdbcli",
		"--log-path", "/var/log/fdb-trace-logs/monitor.log",
	)

	addVolumeMountIfMissing(
		sidecarContainer,
		corev1.VolumeMount{Name: "shared-binaries", MountPath: "/var/fdb/shared-binaries"},
	)
	addVolumeMountIfMissing(
		sidecarContainer,
		corev1.VolumeMount{Name: "fdb-trace-logs", MountPath: "/var/log/fdb-trace-logs"},
	)

	for _, crashObjs := range cluster.Spec.Buggify.CrashLoopContainers {
		for _, pid := range crashObjs.Targets {
			if pid == processGroup.ProcessGroupID || pid == "*" {
				switch crashObjs.ContainerName {
				case mainContainer.Name:
					mainContainer.Command = []string{"crash-loop"}
					mainContainer.Args = []string{"crash-loop"}
				case sidecarContainer.Name:
					sidecarContainer.Command = []string{"crash-loop"}
					sidecarContainer.Args = []string{"crash-loop"}
				}
			}
		}
	}

	return nil
}

// ensureSecurityContextIsPresent sets the SecurityContext for a container is absent and ensures the ReadOnlyRootFilesystem
// is set to true if not set.
func ensureSecurityContextIsPresent(container *corev1.Container) {
	if container.SecurityContext == nil {
		container.SecurityContext = &corev1.SecurityContext{}
	}

	if container.SecurityContext.ReadOnlyRootFilesystem == nil {
		container.SecurityContext.ReadOnlyRootFilesystem = new(true)
	}
}

func setAffinityForFaultDomain(
	cluster *fdbv1beta2.FoundationDBCluster,
	podSpec *corev1.PodSpec,
	processClass fdbv1beta2.ProcessClass,
) {
	faultDomainKey := cluster.Spec.FaultDomain.Key
	if faultDomainKey == "" {
		faultDomainKey = corev1.LabelHostname
	}

	if faultDomainKey != fdbv1beta2.NoneFaultDomainKey &&
		faultDomainKey != "foundationdb.org/kubernetes-cluster" {
		if podSpec.Affinity == nil {
			podSpec.Affinity = &corev1.Affinity{}
		}

		if podSpec.Affinity.PodAntiAffinity == nil {
			podSpec.Affinity.PodAntiAffinity = &corev1.PodAntiAffinity{}
		}

		labelSelectors := make(map[string]string, len(cluster.GetMatchLabels())+1)
		maps.Copy(labelSelectors, cluster.GetMatchLabels())

		processClassLabel := cluster.GetProcessClassLabel()
		labelSelectors[processClassLabel] = string(processClass)

		podSpec.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution = append(
			podSpec.Affinity.PodAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution,
			corev1.WeightedPodAffinityTerm{
				Weight: 1,
				PodAffinityTerm: corev1.PodAffinityTerm{
					TopologyKey:   faultDomainKey,
					LabelSelector: &metav1.LabelSelector{MatchLabels: labelSelectors},
				},
			},
		)
	}
}

func addVolumeIfMissing(podSpec *corev1.PodSpec, volume corev1.Volume) {
	for _, existing := range podSpec.Volumes {
		if existing.Name == volume.Name {
			return
		}
	}
	podSpec.Volumes = append(podSpec.Volumes, volume)
}

func addVolumeMountIfMissing(container *corev1.Container, mount corev1.VolumeMount) {
	for _, existing := range container.VolumeMounts {
		if existing.Name == mount.Name {
			return
		}
	}
	container.VolumeMounts = append(container.VolumeMounts, mount)
}

func configureVolumesForContainers(
	cluster *fdbv1beta2.FoundationDBCluster,
	podSpec *corev1.PodSpec,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) {
	useUnifiedImage := cluster.UseUnifiedImage()
	monitorConfKey := GetConfigMapMonitorConfEntry(
		processGroup.ProcessClass,
		cluster.DesiredImageType(),
		cluster.GetDesiredServersPerPod(processGroup.ProcessClass),
	)

	var monitorConfFile string
	if useUnifiedImage {
		monitorConfFile = "config.json"
	} else {
		monitorConfFile = "fdbmonitor.conf"
	}

	configMapItems := []corev1.KeyToPath{
		{Key: monitorConfKey, Path: monitorConfFile},
		{Key: fdbv1beta2.ClusterFileKey, Path: "fdb.cluster"},
	}

	if len(cluster.Spec.TrustedCAs) > 0 {
		configMapItems = append(
			configMapItems,
			corev1.KeyToPath{Key: fdbv1beta2.CaFileKey, Path: "ca.pem"},
		)
	}

	if useUnifiedImage && UseSharedBinaryLauncher(cluster) {
		configMapItems = append(
			configMapItems,
			corev1.KeyToPath{Key: fdbv1beta2.SharedBinaryVersionKey, Path: sharedBinaryVersionFile},
		)
	}

	var mainVolumeSource corev1.VolumeSource
	if processGroup.ProcessClass.IsStateful() {
		mainVolumeSource.PersistentVolumeClaim = &corev1.PersistentVolumeClaimVolumeSource{
			ClaimName: processGroup.GetPvcName(cluster),
		}
	} else {
		mainVolumeSource.EmptyDir = &corev1.EmptyDirVolumeSource{}
	}

	volumes := []corev1.Volume{
		{Name: "data", VolumeSource: mainVolumeSource},
	}

	if useUnifiedImage {
		volumes = append(
			volumes,
			corev1.Volume{
				Name:         "shared-binaries",
				VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
			},
		)
	} else {
		volumes = append(
			volumes,
			corev1.Volume{
				Name:         "dynamic-conf",
				VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
			},
		)
	}
	volumes = append(
		volumes,
		corev1.Volume{
			Name: "config-map",
			VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{
					Name: getConfigMapName(cluster.Name),
				},
				Items: configMapItems,
			}},
		},
		corev1.Volume{
			Name:         "fdb-trace-logs",
			VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
		},
	)

	for _, volume := range volumes {
		addVolumeIfMissing(podSpec, volume)
	}
}

func configureNoSchedule(
	podSpec *corev1.PodSpec,
	processGroupID fdbv1beta2.ProcessGroupID,
	noSchedules []fdbv1beta2.ProcessGroupID,
) {
	for _, noSchedulePID := range noSchedules {
		if processGroupID != noSchedulePID {
			continue
		}

		if podSpec.Affinity == nil {
			podSpec.Affinity = &corev1.Affinity{}
		}

		if podSpec.Affinity.NodeAffinity == nil {
			podSpec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
		}

		if podSpec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution == nil {
			podSpec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution = &corev1.NodeSelector{}
		}

		podSpec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms = []corev1.NodeSelectorTerm{
			{
				MatchExpressions: []corev1.NodeSelectorRequirement{{
					Key:      fdbv1beta2.NodeSelectorNoScheduleLabel,
					Operator: corev1.NodeSelectorOpIn,
					Values:   []string{"true"},
				}},
			},
		}
	}
}

// getPodVersion returns the FDB version that is used to select the images of a Pod. During a protocol compatible
// upgrade this is the new version, otherwise the running version is used to ensure that the Pods are not updated
// during a version incompatible upgrade.
func getPodVersion(cluster *fdbv1beta2.FoundationDBCluster) string {
	if cluster.VersionCompatibleUpgradeInProgress() {
		return cluster.Spec.Version
	}

	return cluster.GetRunningVersion()
}

// getMainContainerVersion returns the FDB version that is used to select the image of the main container. If the image
// is pinned, this is the monitor version. If the monitor version is changed to the same version as the version of the
// cluster, e.g. to roll the pinned image forward together with an upgrade, the image is not pinned anymore and the
// cluster is upgraded like a cluster without a pinned image. The image of the main container follows the Pod version,
// which means that the Pods are replaced as part of the upgrade, instead of being updated in-place.
func getMainContainerVersion(cluster *fdbv1beta2.FoundationDBCluster) string {
	if !cluster.UsePinnedMainContainerImage() || cluster.MonitorVersionEqualsVersion() {
		return getPodVersion(cluster)
	}

	return cluster.GetMonitorVersion()
}

// needsSharedBinary returns true if the main container image is pinned and the version of the Pod is a different patch
// version of the pinned version. The monitor would use the binary of the main container if the versions are protocol
// compatible. If the version is not protocol compatible with the pinned version the monitor already starts the staged
// binary and if the versions are equal the binary of the main container is the desired one.
func needsSharedBinary(cluster *fdbv1beta2.FoundationDBCluster) bool {
	if !cluster.UsePinnedMainContainerImage() {
		return false
	}

	monitorVersion, err := fdbv1beta2.ParseFdbVersion(cluster.GetMonitorVersion())
	if err != nil {
		return false
	}

	podVersion, err := fdbv1beta2.ParseFdbVersion(getPodVersion(cluster))
	if err != nil {
		return false
	}

	return monitorVersion.IsProtocolCompatible(podVersion) && !monitorVersion.Equal(podVersion)
}

// UseSharedBinaryLauncher returns true if the Pods must be created in a way that the monitor in the main container
// always starts the binary that was staged by the sidecar, see needsSharedBinary. This is done with a version file that
// is never protocol compatible. Monitors that support the UseSharedBinary option in the process configuration are
// configured with the option, see UseSharedBinaryConfig.
func UseSharedBinaryLauncher(cluster *fdbv1beta2.FoundationDBCluster) bool {
	return needsSharedBinary(cluster) && !cluster.MonitorSupportsSharedBinaryConfig()
}

// SharedBinaryDirectory is the directory in the main container where the staged binaries of the sidecar are located. The
// monitor starts the fdbserver binary from a subdirectory with the version name, if the staged binary must be used.
const SharedBinaryDirectory = "/var/fdb/shared-binaries/bin"

// GetSharedBinaryDirectory returns the directory the monitor starts the fdbserver binary from, if it uses the binary that
// was staged by the sidecar for the provided version.
func GetSharedBinaryDirectory(version string) string {
	parsedVersion, err := fdbv1beta2.ParseFdbVersion(version)
	if err != nil {
		return path.Join(SharedBinaryDirectory, version)
	}

	return path.Join(SharedBinaryDirectory, parsedVersion.String())
}

// MonitorMustUseStagedBinary returns true if the monitors of the Pods must start the fdbserver binary that was staged by
// the sidecar for the version of the cluster, because the main container image is pinned to a different version. This is
// the case for all Pods that are restarted in-place.
func MonitorMustUseStagedBinary(cluster *fdbv1beta2.FoundationDBCluster) bool {
	return cluster.UsePinnedMainContainerImage() && !cluster.MonitorVersionEqualsVersion()
}

// monitorStartsStagedBinary returns true if the monitor of the Pod starts the staged binary of the version of the cluster.
// The monitor always starts the staged binary if its version is not protocol compatible with the version of the cluster.
// Otherwise, the monitor must be configured to do so. This is used to simulate the behavior of the monitor in tests.
func monitorStartsStagedBinary(cluster *fdbv1beta2.FoundationDBCluster, pod *corev1.Pod) bool {
	if !MonitorMustUseStagedBinary(cluster) {
		return false
	}

	monitorVersion, err := fdbv1beta2.ParseFdbVersion(cluster.GetMonitorVersion())
	if err != nil {
		return false
	}

	version, err := fdbv1beta2.ParseFdbVersion(cluster.Spec.Version)
	if err != nil {
		return false
	}

	return !monitorVersion.IsProtocolCompatible(version) ||
		UseSharedBinaryConfig(cluster) ||
		PodUsesSharedBinaryLauncher(pod)
}

// UseSharedBinaryConfig returns true if the process configuration must contain the UseSharedBinary option, to make the
// monitor always start the binary that was staged by the sidecar, see needsSharedBinary.
func UseSharedBinaryConfig(cluster *fdbv1beta2.FoundationDBCluster) bool {
	return needsSharedBinary(cluster) && cluster.MonitorSupportsSharedBinaryConfig()
}

const (
	// versionFileFlag is the flag of the monitor to define the path to the file that contains the version of the
	// monitor container.
	versionFileFlag = "--version-file"

	// mainContainerVersionFlag is the flag of the monitor that defines the version of the main container for the
	// sidecar.
	mainContainerVersionFlag = "--main-container-version"

	// sharedBinaryVersionFile is the name of the file in the config-map volume that contains the SharedBinaryVersionKey.
	sharedBinaryVersionFile = "shared-binary-version"
)

// PodUsesSharedBinaryLauncher returns true if the Pod was created with the settings to always start the binary that
// was staged by the sidecar, see UseSharedBinaryLauncher.
func PodUsesSharedBinaryLauncher(pod *corev1.Pod) bool {
	for _, container := range pod.Spec.Containers {
		if container.Name != fdbv1beta2.MainContainerName {
			continue
		}

		return slices.Contains(container.Args, versionFileFlag)
	}

	return false
}

// GetPodSpec builds a pod spec for a FoundationDB pod
func GetPodSpec(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (*corev1.PodSpec, error) {
	processSettings := cluster.GetProcessSettings(processGroup.ProcessClass)
	podSpec := processSettings.PodTemplate.Spec.DeepCopy()
	useUnifiedImage := cluster.UseUnifiedImage()

	mainContainer, sidecarContainer, err := getContainers(podSpec)
	if err != nil {
		return nil, err
	}

	initContainer, err := getInitContainer(useUnifiedImage, podSpec)
	if err != nil {
		return nil, err
	}

	desiredVersion := getPodVersion(cluster)

	// If the main container image is pinned, the image doesn't change with the FDB version.
	mainContainerVersion := getMainContainerVersion(cluster)

	image, err := GetImage(
		mainContainer.Image,
		cluster.Spec.MainContainer.ImageConfigs,
		mainContainerVersion,
		false,
	)
	if err != nil {
		return nil, err
	}
	mainContainer.Image = image

	extendEnv(
		mainContainer,
		corev1.EnvVar{Name: fdbv1beta2.EnvNameClusterFile, Value: "/var/dynamic-conf/fdb.cluster"},
	)

	if len(cluster.Spec.TrustedCAs) > 0 {
		extendEnv(
			mainContainer,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameTLSCaFile, Value: "/var/dynamic-conf/ca.pem"},
		)
	}

	logGroup := cluster.GetLogGroup()

	podName := processGroup.GetPodName(cluster)
	if useUnifiedImage {
		err = configureContainersForUnifiedImages(
			cluster,
			mainContainer,
			sidecarContainer,
			processGroup,
			desiredVersion,
		)
		if err != nil {
			return nil, err
		}
	} else {
		mainContainer.Command = []string{"sh", "-c"}

		args := "fdbmonitor --conffile /var/dynamic-conf/fdbmonitor.conf" +
			" --lockfile /var/dynamic-conf/fdbmonitor.lockfile" +
			" --loggroup " + logGroup +
			" >> /var/log/fdb-trace-logs/fdbmonitor-$(date '+%Y-%m-%d').log 2>&1"

		for _, crashObjs := range cluster.Spec.Buggify.CrashLoopContainers {
			for _, pid := range crashObjs.Targets {
				if (pid == processGroup.ProcessGroupID || pid == "*") &&
					crashObjs.ContainerName == mainContainer.Name {
					args = "crash-loop"
					break
				}
			}
		}

		mainContainer.Args = []string{args}
		addVolumeMountIfMissing(
			mainContainer,
			corev1.VolumeMount{Name: "data", MountPath: "/var/fdb/data"},
		)
		addVolumeMountIfMissing(
			mainContainer,
			corev1.VolumeMount{Name: "dynamic-conf", MountPath: "/var/dynamic-conf"},
		)
		addVolumeMountIfMissing(
			mainContainer,
			corev1.VolumeMount{Name: "fdb-trace-logs", MountPath: "/var/log/fdb-trace-logs"},
		)

		err = configureSidecarContainerForCluster(
			cluster,
			podName,
			initContainer,
			true,
			processGroup.ProcessGroupID,
			desiredVersion,
		)
		if err != nil {
			return nil, err
		}

		err = configureSidecarContainerForCluster(
			cluster,
			podName,
			sidecarContainer,
			false,
			processGroup.ProcessGroupID,
			desiredVersion,
		)
		if err != nil {
			return nil, err
		}

		serversPerPod := cluster.GetDesiredServersPerPod(processGroup.ProcessClass)
		if serversPerPod > 1 {
			extendEnv(
				sidecarContainer,
				corev1.EnvVar{
					Name:  processGroup.ProcessClass.GetServersPerPodEnvName(),
					Value: strconv.Itoa(serversPerPod),
				},
			)
		}
	}

	ensureSecurityContextIsPresent(mainContainer)
	ensureSecurityContextIsPresent(sidecarContainer)
	setAffinityForFaultDomain(cluster, podSpec, processGroup.ProcessClass)
	configureVolumesForContainers(cluster, podSpec, processGroup)
	configureNoSchedule(podSpec, processGroup.ProcessGroupID, cluster.Spec.Buggify.NoSchedule)

	if useUnifiedImage {
		var writeIdx int
		for _, container := range podSpec.InitContainers {
			// Skip the init container for the unified image.
			if container.Name == fdbv1beta2.InitContainerName {
				continue
			}

			podSpec.InitContainers[writeIdx] = container
			writeIdx++
		}

		podSpec.InitContainers = podSpec.InitContainers[:writeIdx]
	} else {
		replaceContainers(podSpec.InitContainers, initContainer)
	}

	replaceContainers(podSpec.Containers, mainContainer, sidecarContainer)

	headlessService := GetHeadlessService(cluster)

	if headlessService != nil {
		podSpec.Hostname = podName
		podSpec.Subdomain = headlessService.Name
	}

	return podSpec, nil
}

// configureSidecarContainerForCluster sets up a sidecar container for a sidecar
// in the FDB cluster.
func configureSidecarContainerForCluster(
	cluster *fdbv1beta2.FoundationDBCluster,
	podName string,
	container *corev1.Container,
	initMode bool,
	processGroupID fdbv1beta2.ProcessGroupID,
	fdbVersion string,
) error {
	return configureSidecarContainer(
		container,
		initMode,
		processGroupID,
		podName,
		fdbVersion,
		cluster,
		cluster.Spec.SidecarContainer.ImageConfigs,
		false,
		false,
	)
}

// configureSidecarContainerForBackup sets up a sidecar container for the init
// container for a backup process.
func configureSidecarContainerForBackup(
	backup *fdbv1beta2.FoundationDBBackup,
	container *corev1.Container,
) error {
	imageConfigs := backup.Spec.SidecarContainer.ImageConfigs
	if backup.UseUnifiedImage() {
		imageConfigs = backup.Spec.MainContainer.ImageConfigs
	}

	return configureSidecarContainer(
		container,
		true,
		"",
		"",
		backup.Spec.Version,
		nil,
		imageConfigs,
		ptr.Deref(backup.Spec.AllowTagOverride, false),
		backup.UseUnifiedImage(),
	)
}

// configureSidecarContainer sets up a foundationdb-kubernetes-sidecar container.
func configureSidecarContainer(
	container *corev1.Container,
	initMode bool,
	processGroupID fdbv1beta2.ProcessGroupID,
	podName string,
	versionString string,
	optionalCluster *fdbv1beta2.FoundationDBCluster,
	imageConfigs []fdbv1beta2.ImageConfig,
	allowTagOverride bool,
	useUnifiedImage bool,
) error {
	sidecarEnv := make([]corev1.EnvVar, 0, 4)

	hasTrustedCAs := optionalCluster != nil && len(optionalCluster.Spec.TrustedCAs) > 0

	var sidecarArgs []string

	sidecarArgs = []string{
		"--copy-file", "fdb.cluster",
	}
	if hasTrustedCAs {
		sidecarArgs = append(sidecarArgs, "--copy-file", "ca.pem")
	}

	if optionalCluster == nil {
		sidecarArgs = append(sidecarArgs, "--require-not-empty")
		sidecarArgs = append(sidecarArgs, "fdb.cluster")
	}

	if optionalCluster != nil {
		sidecarArgs = append(sidecarArgs,
			"--input-monitor-conf", "fdbmonitor.conf",
			"--copy-binary", "fdbserver",
			"--copy-binary", "fdbcli",
			"--main-container-version", versionString,
		)

		cluster := optionalCluster
		if cluster.GetPodIPFamily() != fdbv1beta2.PodIPFamilyUnset {
			sidecarArgs = append(sidecarArgs, "--public-ip-family")
			sidecarArgs = append(sidecarArgs, strconv.Itoa(cluster.GetPodIPFamily()))
			if cluster.IsPodIPFamily6() {
				// this is required to configure the Pods to listen for any incoming connection
				// from any available IPv6 address on port 8080
				sidecarArgs = append(sidecarArgs, "--bind-address", "[::]:8080")
			}
		}

		if cluster.NeedsExplicitListenAddress() {
			sidecarArgs = append(sidecarArgs, "--substitute-variable", fdbv1beta2.EnvNamePodIP)
		}

		for _, substitution := range cluster.Spec.SidecarVariables {
			sidecarArgs = append(sidecarArgs, "--substitute-variable", substitution)
		}

		sidecarEnv = append(
			sidecarEnv,
			getEnvForMonitorConfigSubstitution(cluster, processGroupID)...)

		if cluster.DefineDNSLocalityFields() {
			sidecarArgs = append(sidecarArgs, "--substitute-variable", fdbv1beta2.EnvNameDNSName)
			sidecarEnv = append(
				sidecarEnv,
				corev1.EnvVar{
					Name:  fdbv1beta2.EnvNameDNSName,
					Value: GetPodDNSName(cluster, podName),
				},
			)
		}

		if !initMode {
			if cluster.GetSidecarContainerEnableLivenessProbe() && container.LivenessProbe == nil {
				// We can't use a HTTP handler here since the server
				// requires a client certificate
				container.LivenessProbe = &corev1.Probe{
					ProbeHandler: corev1.ProbeHandler{
						TCPSocket: &corev1.TCPSocketAction{
							Port: intstr.IntOrString{IntVal: 8080},
						},
					},
					TimeoutSeconds:   1,
					PeriodSeconds:    30,
					FailureThreshold: 5,
				}
			}

			if cluster.GetSidecarContainerEnableReadinessProbe() &&
				container.ReadinessProbe == nil {
				container.ReadinessProbe = &corev1.Probe{
					ProbeHandler: corev1.ProbeHandler{
						TCPSocket: &corev1.TCPSocketAction{
							Port: intstr.IntOrString{IntVal: 8080},
						},
					},
				}
			}
		}
	}

	if initMode {
		if useUnifiedImage {
			sidecarArgs = append(
				sidecarArgs,
				"--mode",
				"init",
				"--output-dir",
				"/var/output-files",
				"--input-dir",
				"/var/input-files",
			)
		} else {
			sidecarArgs = append(sidecarArgs, "--init-mode")
		}
	}

	extendEnv(container, sidecarEnv...)

	var overrides fdbv1beta2.ContainerOverrides

	if optionalCluster != nil {
		overrides = optionalCluster.Spec.SidecarContainer
	}

	if len(imageConfigs) > 0 {
		overrides.ImageConfigs = imageConfigs
	} else {
		overrides.ImageConfigs = []fdbv1beta2.ImageConfig{
			{BaseImage: fdbv1beta2.FoundationDBSidecarBaseImage, TagSuffix: "-1"},
		}
	}

	if overrides.EnableTLS && !initMode {
		sidecarArgs = append(sidecarArgs, "--tls")
	}

	if optionalCluster != nil {
		for _, crashObjs := range optionalCluster.Spec.Buggify.CrashLoopContainers {
			for _, pid := range crashObjs.Targets {
				if (pid == "*" || pid == processGroupID) &&
					crashObjs.ContainerName == container.Name {
					sidecarArgs = []string{"crash-loop"}
				}
			}
		}
	}

	if len(sidecarArgs) > 0 {
		container.Args = sidecarArgs
	}

	addVolumeMountIfMissing(
		container,
		corev1.VolumeMount{Name: "config-map", MountPath: "/var/input-files"},
	)
	addVolumeMountIfMissing(
		container,
		corev1.VolumeMount{Name: "dynamic-conf", MountPath: "/var/output-files"},
	)

	image, err := GetImage(container.Image, overrides.ImageConfigs, versionString, allowTagOverride)
	if err != nil {
		return err
	}
	container.Image = image

	ensureSecurityContextIsPresent(container)

	if initMode {
		return nil
	}

	extendEnv(
		container,
		corev1.EnvVar{
			Name:  fdbv1beta2.EnvNameTLSVerifyPeers,
			Value: overrides.PeerVerificationRules,
		},
	)

	if hasTrustedCAs {
		extendEnv(
			container,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameTLSCaFile, Value: "/var/input-files/ca.pem"},
		)
	}

	return nil
}

// getEnvForMonitorConfigSubstitution provides the environment variables that
// are used for substituting variables into the monitor config.
func getEnvForMonitorConfigSubstitution(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroupID fdbv1beta2.ProcessGroupID,
) []corev1.EnvVar {
	env := make([]corev1.EnvVar, 0)

	publicIPSource := cluster.Spec.Routing.PublicIPSource
	usePublicIPFromService := publicIPSource != nil &&
		*publicIPSource == fdbv1beta2.PublicIPSourceService

	var publicIPKey string
	if usePublicIPFromService {
		publicIPKey = fmt.Sprintf("metadata.annotations['%s']", fdbv1beta2.PublicIPAnnotation)
	} else {
		if cluster.GetPodIPFamily() == fdbv1beta2.PodIPFamilyUnset {
			publicIPKey = "status.podIP"
		} else {
			publicIPKey = "status.podIPs"
		}
	}
	env = append(
		env,
		corev1.EnvVar{Name: fdbv1beta2.EnvNamePublicIP, ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: publicIPKey},
		}},
	)

	if cluster.NeedsExplicitListenAddress() {
		podIPKey := ""
		if cluster.GetPodIPFamily() == fdbv1beta2.PodIPFamilyUnset {
			podIPKey = "status.podIP"
		} else {
			podIPKey = "status.podIPs"
		}
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNamePodIP, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: podIPKey},
			}},
		)
	}

	faultDomainKey := cluster.Spec.FaultDomain.Key
	if faultDomainKey == "" {
		faultDomainKey = corev1.LabelHostname
	}

	faultDomainSource := cluster.Spec.FaultDomain.ValueFrom
	if faultDomainSource == "" {
		faultDomainSource = "spec.nodeName"
	}

	switch faultDomainKey {
	case fdbv1beta2.NoneFaultDomainKey:
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameMachineID, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"},
			}},
		)
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameZoneID, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"},
			}},
		)
	case "foundationdb.org/kubernetes-cluster":
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameMachineID, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"},
			}},
		)
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameZoneID, Value: cluster.Spec.FaultDomain.Value},
		)
	default:
		env = append(
			env,
			corev1.EnvVar{Name: fdbv1beta2.EnvNameMachineID, ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{FieldPath: "spec.nodeName"},
			}},
		)
		if !strings.HasPrefix(faultDomainSource, "$") {
			env = append(
				env,
				corev1.EnvVar{Name: fdbv1beta2.EnvNameZoneID, ValueFrom: &corev1.EnvVarSource{
					FieldRef: &corev1.ObjectFieldSelector{FieldPath: faultDomainSource},
				}},
			)
		}
	}

	env = append(
		env,
		corev1.EnvVar{Name: fdbv1beta2.EnvNameInstanceID, Value: string(processGroupID)},
	)

	return env
}

// GetPvc builds a persistent volume claim for a FoundationDB process group.
func GetPvc(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (*corev1.PersistentVolumeClaim, error) {
	if !processGroup.ProcessClass.IsStateful() {
		return nil, nil
	}

	processSettings := cluster.GetProcessSettings(processGroup.ProcessClass)
	var pvc *corev1.PersistentVolumeClaim
	if processSettings.VolumeClaimTemplate != nil {
		pvc = processSettings.VolumeClaimTemplate.DeepCopy()
	} else {
		pvc = &corev1.PersistentVolumeClaim{}
	}

	pvc.ObjectMeta = GetPvcMetadata(cluster, processGroup.ProcessClass, processGroup.ProcessGroupID)
	pvc.Name = processGroup.GetPvcName(cluster)

	if pvc.Spec.AccessModes == nil {
		pvc.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
	}

	if pvc.Spec.Resources.Requests == nil {
		pvc.Spec.Resources.Requests = corev1.ResourceList{}
	}

	storage := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	if (&storage).IsZero() {
		pvc.Spec.Resources.Requests[corev1.ResourceStorage] = resource.MustParse("128G")
	}

	specHash, err := GetJSONHash(pvc.Spec)
	if err != nil {
		return nil, err
	}

	if pvc.Annotations == nil {
		pvc.Annotations = make(map[string]string, 1)
	}
	pvc.Annotations[fdbv1beta2.LastSpecKey] = specHash

	return pvc, nil
}

// replaceContainers overwrites the containers in a list with new containers
// that have the same name.
func replaceContainers(containers []corev1.Container, newContainers ...*corev1.Container) {
	for index, container := range containers {
		for _, newContainer := range newContainers {
			if container.Name == newContainer.Name {
				containers[index] = *newContainer
			}
		}
	}
}

// extendEnv adds environment variables to an existing environment, unless
// environment variables with the same name are already present.
func extendEnv(container *corev1.Container, env ...corev1.EnvVar) {
	existingVars := make(map[string]bool, len(container.Env))

	for _, envVar := range container.Env {
		existingVars[envVar.Name] = true
	}

	for _, envVar := range env {
		if !existingVars[envVar.Name] {
			container.Env = append(container.Env, envVar)
			existingVars[envVar.Name] = true
		}
	}
}

// GetBackupDeploymentName returns the name for the associated deployment for the FoundationDBBackup.
func GetBackupDeploymentName(backup *fdbv1beta2.FoundationDBBackup) string {
	return fmt.Sprintf("%s-backup-agents", backup.Name)
}

// GetBackupDeployment builds a deployment for backup agents for a cluster.
func GetBackupDeployment(backup *fdbv1beta2.FoundationDBBackup) (*appsv1.Deployment, error) {
	agentCount := int32(backup.GetDesiredAgentCount())
	if agentCount == 0 {
		return nil, nil
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:   backup.Namespace,
			Name:        GetBackupDeploymentName(backup),
			Annotations: map[string]string{},
			Labels:      map[string]string{},
		},
	}
	deployment.Spec.Replicas = &agentCount
	deployment.OwnerReferences = BuildOwnerReference(backup.TypeMeta, backup.ObjectMeta)

	if backup.Spec.BackupDeploymentMetadata != nil {
		maps.Copy(deployment.Labels, backup.Spec.BackupDeploymentMetadata.Labels)
		maps.Copy(
			deployment.Annotations,
			backup.Spec.BackupDeploymentMetadata.Annotations,
		)
	}
	deployment.Labels[fdbv1beta2.BackupDeploymentLabel] = string(backup.UID)

	var podTemplate *corev1.PodTemplateSpec
	if backup.Spec.PodTemplateSpec != nil {
		podTemplate = backup.Spec.PodTemplateSpec.DeepCopy()
	} else {
		podTemplate = &corev1.PodTemplateSpec{}
	}

	var mainContainer *corev1.Container
	var initContainer *corev1.Container

	for index, container := range podTemplate.Spec.Containers {
		if container.Name == fdbv1beta2.MainContainerName {
			mainContainer = &podTemplate.Spec.Containers[index]
		}
	}

	for index, container := range podTemplate.Spec.InitContainers {
		if container.Name == fdbv1beta2.InitContainerName {
			initContainer = &podTemplate.Spec.InitContainers[index]
		}
	}

	if mainContainer == nil {
		containers := make([]corev1.Container, 0, 1+len(podTemplate.Spec.Containers))
		containers = append(containers, corev1.Container{Name: fdbv1beta2.MainContainerName})
		containers = append(containers, podTemplate.Spec.Containers...)
		mainContainer = &containers[0]
		podTemplate.Spec.Containers = containers
	}

	if len(backup.Spec.MainContainer.ImageConfigs) == 0 {
		if backup.UseUnifiedImage() {
			backup.Spec.MainContainer.ImageConfigs = []fdbv1beta2.ImageConfig{
				{
					BaseImage: fdbv1beta2.FoundationDBKubernetesBaseImage,
				},
			}
		} else {
			backup.Spec.MainContainer.ImageConfigs = []fdbv1beta2.ImageConfig{
				{
					BaseImage: fdbv1beta2.FoundationDBBaseImage,
				},
			}
		}
	}

	if len(backup.Spec.SidecarContainer.ImageConfigs) == 0 {
		if !backup.UseUnifiedImage() {
			backup.Spec.SidecarContainer.ImageConfigs = []fdbv1beta2.ImageConfig{
				{
					BaseImage: fdbv1beta2.FoundationDBSidecarBaseImage,
					TagSuffix: "-1",
				},
			}
		}
	}

	image, err := GetImage(
		mainContainer.Image,
		backup.Spec.MainContainer.ImageConfigs,
		backup.Spec.Version,
		ptr.Deref(backup.Spec.AllowTagOverride, false),
	)
	if err != nil {
		return nil, err
	}

	// Right now the main container only starts the backup agent without doing anything special.
	mainContainer.Image = image
	// Add locality flags so backup agents don't appear at LB Distance=2.
	// Without locality, backup task transactions can time out.
	mainContainer.Command = []string{"backup_agent"}
	args := []string{
		"--log",
		"--logdir",
		"/var/log/fdb-trace-logs",
		// TODO (johscheuer): We should make this more flexible and allow users to define the one they want.
		"--locality_zoneid=$(FDB_ZONE_ID)",
		"--locality_machineid=$(FDB_MACHINE_ID)",
	}

	// Locality environment variables for backup agents.
	// Zone ID is static so all backup agents are logically grouped together.
	// Machine ID uses pod name for uniqueness.
	// This gives LB Distance=1 which prevents transaction timeouts.
	if backup.Spec.DataCenter != "" {
		args = append(args, fmt.Sprintf("--locality_dcid=%s", backup.Spec.DataCenter))
	}

	if len(backup.Spec.CustomParameters) > 0 {
		err := backup.Spec.CustomParameters.ValidateCustomParametersWithProtectedParameters(
			map[string]fdbv1beta2.None{
				"locality_zoneid":    {},
				"locality_machineid": {},
				"locality_dcid":      {},
			},
		)
		if err != nil {
			return nil, err
		}

		for _, customParameter := range backup.Spec.CustomParameters {
			args = append(args, fmt.Sprintf("--%s", customParameter))
		}
	}

	mainContainer.Args = args
	if mainContainer.Env == nil {
		mainContainer.Env = make([]corev1.EnvVar, 0, 1)
	}

	extendEnv(
		mainContainer,
		corev1.EnvVar{
			Name:  fdbv1beta2.EnvNameClusterFile,
			Value: "/var/dynamic-conf/fdb.cluster",
		},
	)

	extendEnv(
		mainContainer,
		corev1.EnvVar{
			Name:  fdbv1beta2.EnvNameZoneID,
			Value: backup.Name,
		},
		corev1.EnvVar{
			Name: fdbv1beta2.EnvNameMachineID,
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "metadata.name",
				},
			},
		},
	)

	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "logs", MountPath: "/var/log/fdb-trace-logs"},
	)
	addVolumeMountIfMissing(
		mainContainer,
		corev1.VolumeMount{Name: "dynamic-conf", MountPath: "/var/dynamic-conf"},
	)

	if mainContainer.Resources.Requests == nil {
		mainContainer.Resources.Requests = corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("1"),
			corev1.ResourceMemory: resource.MustParse("8Gi"),
		}
	}

	if mainContainer.Resources.Limits == nil {
		mainContainer.Resources.Limits = mainContainer.Resources.Requests
	}

	if initContainer == nil {
		podTemplate.Spec.InitContainers = append(
			podTemplate.Spec.InitContainers,
			corev1.Container{Name: fdbv1beta2.InitContainerName},
		)
		// Take the last init container as we just added the new init container.
		initContainer = &podTemplate.Spec.InitContainers[len(podTemplate.Spec.InitContainers)-1]
	}

	err = configureSidecarContainerForBackup(backup, initContainer)
	if err != nil {
		return nil, err
	}

	if podTemplate.Labels == nil {
		podTemplate.Labels = make(map[string]string, 1)
	}
	podTemplate.Labels[fdbv1beta2.BackupDeploymentPodLabel] = deployment.Name
	deployment.Spec.Selector = &metav1.LabelSelector{MatchLabels: map[string]string{
		fdbv1beta2.BackupDeploymentPodLabel: deployment.Name,
	}}

	podTemplate.Spec.Volumes = append(podTemplate.Spec.Volumes,
		corev1.Volume{
			Name: "logs",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		corev1.Volume{
			Name: "dynamic-conf",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		corev1.Volume{
			Name: "config-map",
			VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{
					Name: getConfigMapName(backup.Spec.ClusterName),
				},
				Items: []corev1.KeyToPath{
					{Key: fdbv1beta2.ClusterFileKey, Path: "fdb.cluster"},
				},
			}},
		},
	)

	deployment.Spec.Template = *podTemplate

	specHash, err := GetJSONHash(deployment.Spec)
	if err != nil {
		return nil, err
	}

	deployment.Annotations[fdbv1beta2.LastSpecKey] = specHash

	return deployment, nil
}

// GetServersPerPodForPod returns the count of servers per Pod based on the processClass from the sidecar or 1
func GetServersPerPodForPod(pod *corev1.Pod, pClass fdbv1beta2.ProcessClass) (int, error) {
	// If not specified we will default to 1
	serversPerPod := 1
	if pod == nil {
		return serversPerPod, nil
	}

	for _, container := range pod.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == pClass.GetServersPerPodEnvName() {
				return strconv.Atoi(env.Value)
			}
		}
	}

	return serversPerPod, nil
}

// GetPodMetadata returns the metadata for a specific Pod
func GetPodMetadata(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
	id fdbv1beta2.ProcessGroupID,
	specHash string,
) metav1.ObjectMeta {
	var customMetadata *metav1.ObjectMeta

	processSettings := cluster.GetProcessSettings(processClass)
	if processSettings.PodTemplate != nil {
		customMetadata = &processSettings.PodTemplate.ObjectMeta
	} else {
		customMetadata = nil
	}

	metadata := GetObjectMetadata(cluster, customMetadata, processClass, id)
	if metadata.Annotations == nil {
		metadata.Annotations = make(map[string]string)
	}
	metadata.Annotations[fdbv1beta2.LastSpecKey] = specHash
	metadata.Annotations[fdbv1beta2.PublicIPSourceAnnotation] = string(cluster.GetPublicIPSource())
	metadata.Annotations[fdbv1beta2.ImageTypeAnnotation] = string(cluster.DesiredImageType())
	metadata.Annotations[fdbv1beta2.IPFamilyAnnotation] = strconv.Itoa(cluster.GetPodIPFamily())

	return metadata
}

// GetObjectMetadata returns the ObjectMetadata for a process
func GetObjectMetadata(
	cluster *fdbv1beta2.FoundationDBCluster,
	base *metav1.ObjectMeta,
	processClass fdbv1beta2.ProcessClass,
	id fdbv1beta2.ProcessGroupID,
) metav1.ObjectMeta {
	var metadata *metav1.ObjectMeta

	if base != nil {
		metadata = base.DeepCopy()
	} else {
		metadata = &metav1.ObjectMeta{}
	}
	metadata.Namespace = cluster.Namespace

	if metadata.Labels == nil {
		metadata.Labels = make(map[string]string)
	}

	maps.Copy(metadata.Labels, GetPodLabels(cluster, processClass, string(id)))

	maps.Copy(metadata.Labels, cluster.GetResourceLabels())

	return *metadata
}

// GetPodDNSName determines the fully qualified DNS name for a pod.
func GetPodDNSName(cluster *fdbv1beta2.FoundationDBCluster, podName string) string {
	return fmt.Sprintf(
		"%s.%s.%s.svc.%s",
		podName,
		cluster.Name,
		cluster.Namespace,
		cluster.GetDNSDomain(),
	)
}

// ContainsPod checks if the given Pod is part of the cluster or not.
func ContainsPod(cluster *fdbv1beta2.FoundationDBCluster, pod corev1.Pod) bool {
	clusterMatchingLabels := cluster.GetMatchLabels()
	podLabels := pod.GetLabels()
	if len(clusterMatchingLabels) > len(podLabels) {
		return false
	}
	for clusterLabelKey, clusterLabelValue := range clusterMatchingLabels {
		if podLabelValue, found := podLabels[clusterLabelKey]; !found ||
			clusterLabelValue != podLabelValue {
			return false
		}
	}
	return true
}
