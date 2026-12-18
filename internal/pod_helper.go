/*
 * pod_helper.go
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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"

	monitorapi "github.com/apple/foundationdb/fdbkubernetesmonitor/api"

	fdbv1beta2 "github.com/FoundationDB/fdb-kubernetes-operator/v2/api/v1beta2"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// GetPublicIPsForPod returns the public IPs for a Pod
func GetPublicIPsForPod(pod *corev1.Pod, log logr.Logger) []string {
	if pod == nil {
		return []string{}
	}

	podIPFamily, err := GetIPFamily(pod)
	if err != nil {
		log.Error(err, "Could not parse IP family")
		return []string{pod.Status.PodIP}
	}

	if podIPFamily == fdbv1beta2.PodIPFamilyUnset {
		return []string{pod.Status.PodIP}
	}

	podIPs := pod.Status.PodIPs
	matchingIPs := make([]string, 0, len(podIPs))
	for _, podIP := range podIPs {
		ip := net.ParseIP(podIP.IP)
		if ip == nil {
			log.Error(nil, "Failed to parse IP from pod", "ip", podIP)
			continue
		}
		matches := false
		switch podIPFamily {
		case fdbv1beta2.PodIPFamilyIPv4:
			matches = ip.To4() != nil
		case fdbv1beta2.PodIPFamilyIPv6:
			matches = ip.To4() == nil
		default:
			log.Error(nil, "Could not match IP address against IP family", "family", podIPFamily)
		}
		if matches {
			matchingIPs = append(matchingIPs, podIP.IP)
		}
	}

	return matchingIPs
}

// GetProcessGroupIDFromMeta fetches the process group ID from an object's metadata.
func GetProcessGroupIDFromMeta(
	cluster *fdbv1beta2.FoundationDBCluster,
	metadata metav1.ObjectMeta,
) fdbv1beta2.ProcessGroupID {
	return fdbv1beta2.ProcessGroupID(metadata.Labels[cluster.GetProcessGroupIDLabel()])
}

// GetPodSpecHash builds the hash of the expected spec for a pod.
func GetPodSpecHash(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
	spec *corev1.PodSpec,
) (string, error) {
	var err error
	if spec == nil {
		spec, err = GetPodSpec(cluster, processGroup)
		if err != nil {
			return "", err
		}
	}

	// If the main container image is pinned, the settings that depend on the FDB version are not part of the hash. The
	// sidecar image changes with every FDB version change and is updated in-place by the updateSidecarVersions
	// reconciler. Whether the Pod is able to always start the binary of the sidecar is checked separately, see
	// PodHasDesiredSpec.
	if cluster.UsePinnedMainContainerImage() {
		spec = withoutVersionDependentSettings(spec)
	}

	return GetJSONHash(spec)
}

// PodHasDesiredSpec returns true if the last applied spec hash of the Pod matches the provided hash of the desired spec.
// If the main container image is pinned, the Pod must also be able to start the binary of the sidecar, if the desired
// spec requires it. A Pod that is able to do this is also valid if the desired spec doesn't require it.
func PodHasDesiredSpec(
	cluster *fdbv1beta2.FoundationDBCluster,
	pod *corev1.Pod,
	specHash string,
) bool {
	if pod.Annotations[fdbv1beta2.LastSpecKey] != specHash {
		return false
	}

	if UseSharedBinaryLauncher(cluster) && !PodUsesSharedBinaryLauncher(pod) {
		return false
	}

	return true
}

// GetSpecDifferenceReason returns a message that describes why the Pod doesn't have the desired spec. This method should
// only be used if PodHasDesiredSpec returned false for the Pod.
func GetSpecDifferenceReason(pod *corev1.Pod, specHash string) string {
	currentSpecHash := pod.Annotations[fdbv1beta2.LastSpecKey]
	if currentSpecHash != specHash {
		return fmt.Sprintf("specHash has changed from %s to %s", currentSpecHash, specHash)
	}

	return "the Pod doesn't start the binary of the sidecar but the main container image is pinned, the specHash is " +
		"unchanged: " + specHash
}

// GetFullPodSpecHash builds the hash of the expected spec for a pod, including the sidecar image. This is the hash
// that was used for all clusters before the main container image could be pinned.
func GetFullPodSpecHash(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
) (string, error) {
	spec, err := GetPodSpec(cluster, processGroup)
	if err != nil {
		return "", err
	}

	return GetJSONHash(spec)
}

// withoutVersionDependentSettings returns a copy of the provided spec without the settings that are changed
// depending on the FDB version if the main container image is pinned. These are the image of the sidecar container,
// the settings to always start the binary that was staged by the sidecar and the main container version of the sidecar.
func withoutVersionDependentSettings(spec *corev1.PodSpec) *corev1.PodSpec {
	result := spec.DeepCopy()
	for idx := range result.Containers {
		switch result.Containers[idx].Name {
		case fdbv1beta2.SidecarContainerName:
			result.Containers[idx].Image = ""
			result.Containers[idx].Args = removeFlagWithValue(
				result.Containers[idx].Args,
				mainContainerVersionFlag,
			)
		case fdbv1beta2.MainContainerName:
			result.Containers[idx].Args = removeFlagWithValue(
				result.Containers[idx].Args,
				versionFileFlag,
			)
		}
	}

	for idx := range result.Volumes {
		if result.Volumes[idx].ConfigMap == nil {
			continue
		}

		result.Volumes[idx].ConfigMap.Items = slices.DeleteFunc(
			slices.Clone(result.Volumes[idx].ConfigMap.Items),
			func(item corev1.KeyToPath) bool {
				return item.Key == fdbv1beta2.SharedBinaryVersionKey
			},
		)
	}

	return result
}

// removeFlagWithValue returns the args without the provided flag and its value.
func removeFlagWithValue(args []string, flag string) []string {
	idx := slices.Index(args, flag)
	if idx < 0 || idx+1 >= len(args) {
		return args
	}

	return slices.Concat(args[:idx], args[idx+2:])
}

// GetJSONHash serializes an object to JSON and takes a hash of the resulting
// JSON.
func GetJSONHash(object any) (string, error) {
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	err := encoder.Encode(object)
	if err != nil {
		return "", err
	}
	specHash := hash.Sum(make([]byte, 0))
	return hex.EncodeToString(specHash), nil
}

// PodGenerationHashLength is the number of hex characters returned by
// GetPodGenerationHash — fits under Kubernetes' 63-char label value limit
// while giving 64 bits of entropy.
const PodGenerationHashLength = 16

// GetPodGenerationHash returns a class-scoped hash of the rendered PodSpec,
// truncated to PodGenerationHashLength hex characters for direct use as a
// Kubernetes label value. The spec is rendered with a sentinel
// ProcessGroupID so every pod of the same class produces the same hash;
// any field that flows into GetPodSpec contributes automatically. The hash
// is computed from the same source LastSpecKey uses to drive pod
// replacement, so it rotates exactly when the rendered PodSpec for the
// class changes. See PodTemplateGenerationLabel for the consumer.
func GetPodGenerationHash(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
) (string, error) {
	canonical := &fdbv1beta2.ProcessGroupStatus{
		ProcessClass:   processClass,
		ProcessGroupID: fdbv1beta2.ProcessGroupID(string(processClass) + "-generation"),
	}
	spec, err := GetPodSpec(cluster, canonical)
	if err != nil {
		return "", err
	}
	hash, err := GetJSONHash(spec)
	if err != nil {
		return "", err
	}
	return hash[:PodGenerationHashLength], nil
}

// GetPodLabels creates the labels that we will apply to a Pod
func GetPodLabels(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
	id string,
) map[string]string {
	labels := map[string]string{}

	maps.Copy(labels, cluster.GetMatchLabels())

	if processClass != "" {
		for _, label := range cluster.GetProcessClassLabels() {
			labels[label] = string(processClass)
		}
	}

	if id != "" {
		for _, label := range cluster.GetProcessGroupIDLabels() {
			labels[label] = id
		}
	}

	return labels
}

// GetPodMatchLabels creates the labels that we will use when filtering for a pod.
func GetPodMatchLabels(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
	id string,
) map[string]string {
	labels := map[string]string{}

	maps.Copy(labels, cluster.GetMatchLabels())

	if processClass != "" {
		labels[cluster.GetProcessClassLabel()] = string(processClass)
	}

	if id != "" {
		labels[cluster.GetProcessGroupIDLabel()] = id
	}

	return labels
}

// BuildOwnerReference returns an OwnerReference for the provided input
func BuildOwnerReference(
	ownerType metav1.TypeMeta,
	ownerMetadata metav1.ObjectMeta,
) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion: ownerType.APIVersion,
		Kind:       ownerType.Kind,
		Name:       ownerMetadata.Name,
		UID:        ownerMetadata.UID,
		Controller: new(true),
	}}
}

// GetSinglePodListOptions returns the listOptions to list a single Pod
func GetSinglePodListOptions(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroupID fdbv1beta2.ProcessGroupID,
) []client.ListOption {
	return []client.ListOption{
		client.InNamespace(cluster.Namespace),
		client.MatchingLabels(GetPodMatchLabels(cluster, "", string(processGroupID))),
	}
}

// GetPodListOptions returns the listOptions to list Pods
func GetPodListOptions(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
	id string,
) []client.ListOption {
	return []client.ListOption{
		client.InNamespace(cluster.Namespace),
		client.MatchingLabels(GetPodMatchLabels(cluster, processClass, id)),
	}
}

// GetPvcMetadata returns the metadata for a PVC
func GetPvcMetadata(
	cluster *fdbv1beta2.FoundationDBCluster,
	processClass fdbv1beta2.ProcessClass,
	id fdbv1beta2.ProcessGroupID,
) metav1.ObjectMeta {
	var customMetadata *metav1.ObjectMeta

	processSettings := cluster.GetProcessSettings(processClass)
	if processSettings.VolumeClaimTemplate != nil {
		customMetadata = &processSettings.VolumeClaimTemplate.ObjectMeta
	} else {
		customMetadata = nil
	}

	return GetObjectMetadata(cluster, customMetadata, processClass, id)
}

// GetSidecarImage returns the expected sidecar image for a specific process class
func GetSidecarImage(
	cluster *fdbv1beta2.FoundationDBCluster,
	pClass fdbv1beta2.ProcessClass,
) (string, error) {
	settings := cluster.GetProcessSettings(pClass)

	image := ""
	if settings.PodTemplate != nil {
		for _, container := range settings.PodTemplate.Spec.Containers {
			if container.Name == fdbv1beta2.SidecarContainerName && container.Image != "" {
				image = container.Image
			}
		}
	}

	var imageConfigs []fdbv1beta2.ImageConfig
	if cluster.UseUnifiedImage() {
		imageConfigs = cluster.Spec.MainContainer.ImageConfigs
	} else {
		imageConfigs = cluster.Spec.SidecarContainer.ImageConfigs
	}

	return GetImage(image, imageConfigs, cluster.Spec.Version, false)
}

// GetPublicIPSource determines how a Pod has gotten its public IP.
func GetPublicIPSource(pod *corev1.Pod) (fdbv1beta2.PublicIPSource, error) {
	if pod == nil {
		return "", fmt.Errorf("failed to fetch public IP source from nil Pod")
	}

	source := pod.Annotations[fdbv1beta2.PublicIPSourceAnnotation]
	if source == "" {
		return fdbv1beta2.PublicIPSourcePod, nil
	}
	return fdbv1beta2.PublicIPSource(source), nil
}

// getIPFamilyFromPod returns the IP family from the pod configuration.
func getIPFamilyFromPod(pod *corev1.Pod) (int, error) {
	if GetImageType(pod) == fdbv1beta2.ImageTypeUnified {
		currentData, present := pod.Annotations[monitorapi.CurrentConfigurationAnnotation]
		if !present {
			return fdbv1beta2.PodIPFamilyUnset, fmt.Errorf(
				"could not read current launcher configuration",
			)
		}

		currentConfiguration := monitorapi.ProcessConfiguration{}
		err := json.Unmarshal([]byte(currentData), &currentConfiguration)
		if err != nil {
			return fdbv1beta2.PodIPFamilyUnset, fmt.Errorf(
				"could not parse current process configuration: %w",
				err,
			)
		}

		for _, argument := range currentConfiguration.Arguments {
			if argument.ArgumentType != monitorapi.IPListArgumentType {
				continue
			}

			return validateIPFamily(argument.IPFamily)
		}

		// No IP List setting is defined.
		return fdbv1beta2.PodIPFamilyUnset, nil
	}

	for _, container := range pod.Spec.Containers {
		if container.Name != fdbv1beta2.SidecarContainerName {
			continue
		}

		for indexOfArgument, argument := range container.Args {
			if argument == "--public-ip-family" && indexOfArgument < len(container.Args)-1 {
				return parseIPFamily(container.Args[indexOfArgument+1])
			}
		}
	}

	return fdbv1beta2.PodIPFamilyUnset, nil
}

// validateIPFamily will validate that the IP family is valid and return a pointer.
func validateIPFamily(ipFamily int) (int, error) {
	if ipFamily != fdbv1beta2.PodIPFamilyIPv4 && ipFamily != fdbv1beta2.PodIPFamilyIPv6 &&
		ipFamily != fdbv1beta2.PodIPFamilyUnset {
		return fdbv1beta2.PodIPFamilyUnset, fmt.Errorf("unsupported IP family %d", ipFamily)
	}

	return ipFamily, nil
}

// parseIPFamily will convert a string into the IP family (int pointer) and validate that the value is a valid IP family.
func parseIPFamily(ipFamilyValue string) (int, error) {
	ipFamily, err := strconv.Atoi(ipFamilyValue)
	if err != nil {
		return fdbv1beta2.PodIPFamilyUnset, err
	}

	return validateIPFamily(ipFamily)
}

// GetIPFamily determines the IP family based on the annotation. If the annotation is not present the method will try to
// get the ip family based on the pod spec.
func GetIPFamily(pod *corev1.Pod) (int, error) {
	if pod == nil {
		return fdbv1beta2.PodIPFamilyUnset, fmt.Errorf("failed to fetch IP family from nil Pod")
	}

	ipFamilyValue, ok := pod.Annotations[fdbv1beta2.IPFamilyAnnotation]
	if ipFamilyValue != "" && ok {
		return parseIPFamily(ipFamilyValue)
	}

	// If the annotation is missing, try to get the pod IP family from the pod spec.
	return getIPFamilyFromPod(pod)
}

// PodHasSidecarTLS determines whether a pod currently has TLS enabled for the sidecar process.
// This method should only be used for split images.
func PodHasSidecarTLS(pod *corev1.Pod) bool {
	for _, container := range pod.Spec.Containers {
		if container.Name == fdbv1beta2.SidecarContainerName {
			if slices.Contains(container.Args, "--tls") {
				return true
			}
		}
	}

	return false
}

// PodMetadataCorrect validates if the current pod metadata is correct or if the Pod metadata must be updated.
func PodMetadataCorrect(
	cluster *fdbv1beta2.FoundationDBCluster,
	processGroup *fdbv1beta2.ProcessGroupStatus,
	pod *corev1.Pod,
) (bool, error) {
	correct, err := podMetadataCorrect(
		GetPodMetadata(cluster, processGroup.ProcessClass, processGroup.ProcessGroupID, ""),
		pod,
	)
	if err != nil {
		return false, err
	}

	return correct, nil
}

func podMetadataCorrect(desiredMetadata metav1.ObjectMeta, pod *corev1.Pod) (bool, error) {
	if desiredMetadata.Annotations == nil {
		desiredMetadata.Annotations = make(map[string]string, 1)
	}

	if pod.Spec.NodeName != "" {
		desiredMetadata.Annotations[fdbv1beta2.NodeAnnotation] = pod.Spec.NodeName
	}

	// Ignore the fdbv1beta2.LastSpecKey, this value will be updated by replacing or recreating pods.
	desiredMetadata.Annotations[fdbv1beta2.LastSpecKey] = pod.Annotations[fdbv1beta2.LastSpecKey]
	// Don't change the annotation for the image type, this will require a pod update.
	desiredMetadata.Annotations[fdbv1beta2.ImageTypeAnnotation] = string(
		GetImageTypeFromAnnotation(pod.Annotations),
	)
	// Don't change the IP family annotation, this will require a pod update.
	ipFamily, err := GetIPFamily(pod)
	if err != nil {
		return false, err
	}
	desiredMetadata.Annotations[fdbv1beta2.IPFamilyAnnotation] = strconv.Itoa(ipFamily)

	// Preserve PodTemplateGenerationLabel on surviving pods. When opted in via
	// LabelConfig.IncludePodTemplateGenerationLabel, this label participates
	// in scheduling decisions through TSC matchLabelKeys; rewriting it in
	// place on a surviving pod would let the scheduler see all surviving pods
	// as one generation during a rolling update. It rotates only when
	// updatePods deletes the pod and addPods recreates it with the new spec
	// — same pattern as fdbv1beta2.LastSpecKey above.
	if value, ok := pod.ObjectMeta.Labels[fdbv1beta2.PodTemplateGenerationLabel]; ok {
		if desiredMetadata.Labels == nil {
			desiredMetadata.Labels = make(map[string]string)
		}
		desiredMetadata.Labels[fdbv1beta2.PodTemplateGenerationLabel] = value
	} else {
		// Pod predates the label; don't patch it in place. The label will be
		// applied naturally on recreation.
		delete(desiredMetadata.Labels, fdbv1beta2.PodTemplateGenerationLabel)
	}

	return MetadataCorrect(desiredMetadata, &pod.ObjectMeta), nil
}

// MetadataCorrect validates if the current metadata has the desired annotations and labels.
func MetadataCorrect(desiredMetadata metav1.ObjectMeta, currentMetadata *metav1.ObjectMeta) bool {
	// If the annotations or labels have changed the metadata has to be updated.
	return !MergeLabels(currentMetadata, desiredMetadata) &&
		!MergeAnnotations(currentMetadata, desiredMetadata)
}

// MetadataMatches determines if the current metadata on an object matches the
// metadata specified by the cluster spec.
func MetadataMatches(currentMetadata metav1.ObjectMeta, desiredMetadata metav1.ObjectMeta) bool {
	return containsAll(currentMetadata.Labels, desiredMetadata.Labels) &&
		containsAll(currentMetadata.Annotations, desiredMetadata.Annotations)
}

// MergeLabels merges the labels specified by the operator into
// on object's metadata.
//
// This will return whether the target's labels have changed.
func MergeLabels(target *metav1.ObjectMeta, desired metav1.ObjectMeta) bool {
	if target.Labels == nil && len(desired.Labels) > 0 {
		target.Labels = map[string]string{}
	}

	return mergeMap(target.Labels, desired.Labels)
}

// MergeAnnotations merges the annotations specified by the operator into
// on object's metadata.
//
// This will return whether the target's annotations have changed.
func MergeAnnotations(target *metav1.ObjectMeta, desired metav1.ObjectMeta) bool {
	if target.Annotations == nil && len(desired.Annotations) > 0 {
		target.Annotations = map[string]string{}
	}

	return mergeMap(target.Annotations, desired.Annotations)
}

// mergeMap merges a map into another map.
//
// This will return whether the target's values have changed.
func mergeMap(target map[string]string, desired map[string]string) bool {
	changed := false
	for key, value := range desired {
		if target[key] != value {
			target[key] = value
			changed = true
		}
	}
	return changed
}

// containsAll determines if one map contains all the keys and matching values
// from another map.
func containsAll(current map[string]string, desired map[string]string) bool {
	for key, value := range desired {
		if current[key] != value {
			return false
		}
	}

	return true
}
