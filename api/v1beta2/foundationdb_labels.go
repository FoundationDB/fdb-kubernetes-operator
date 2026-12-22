/*
 * foundationdb_labels.go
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

const (
	// LastSpecKey provides the annotation name we use to store the hash of the
	// pod spec.
	LastSpecKey = "foundationdb.org/last-applied-spec"

	// PodTemplateGenerationLabel is the label name carrying a content hash
	// that identifies a Pod's "generation" — the cohort of pods of the same
	// process class that render to the same desired PodSpec. Its value is the
	// first 16 hex characters of a SHA-256 over the canonical rendered
	// PodSpec for the class, computed from the same source LastSpecKey uses
	// to drive pod replacement, so the label rotates exactly when the
	// rendered PodSpec for the class changes.
	//
	// Suitable for use with TopologySpreadConstraints.matchLabelKeys to scope
	// spread to the cohort of pods sharing the same generation. Emission is
	// opt-in via LabelConfig.IncludePodTemplateGenerationLabel.
	PodTemplateGenerationLabel = "foundationdb.org/pod-template-generation"

	// PodTemplateGenerationRemovalValue is the PodTemplateGenerationLabel value
	// stamped on pods whose process group is marked for removal. It buckets
	// these doomed pods away from any live generation so they do not participate
	// in — and therefore cannot skew — the surviving cohort's topology spread.
	// It is not a 16-hex SHA-256 prefix, so it can never collide with a real
	// generation value.
	PodTemplateGenerationRemovalValue = "marked-for-removal"

	// LastConfigMapKey provides the annotation name we use to store the hash of the
	// config map.
	LastConfigMapKey = "foundationdb.org/last-applied-config-map"

	// BackupDeploymentLabel provides the label we use to connect backup
	// deployments to a cluster.
	BackupDeploymentLabel = "foundationdb.org/backup-for"

	// BackupDeploymentPodLabel provides the label to select Pods for a specific Backup deployment.
	BackupDeploymentPodLabel = "foundationdb.org/deployment-name"

	// PublicIPSourceAnnotation is an annotation key that specifies where a pod
	// gets its public IP from.
	PublicIPSourceAnnotation = "foundationdb.org/public-ip-source"

	// IPFamilyAnnotation is an annotation key that specifies the IP family of the pod.
	IPFamilyAnnotation = "foundationdb.org/ip-family"

	// PublicIPAnnotation is an annotation key that specifies the current public
	// IP for a pod.
	PublicIPAnnotation = "foundationdb.org/public-ip"

	// IsolateProcessGroupAnnotation is the annotation that defines if the current Pod should be isolated. Isolated
	// process groups will shutdown the fdbserver instance but keep the Pod and other Kubernetes resources running
	// for debugging purpose.
	IsolateProcessGroupAnnotation = "foundationdb.org/isolate-process-group"

	// DisableSharedBinaryConfigAnnotation is the annotation on the FoundationDBCluster resource that disables the use of
	// the UseSharedBinary option in the process configuration, even if the monitor of the main container supports it.
	// If the annotation is set to "true", the operator uses the version file of the main container instead. This is an
	// escape hatch in case the operator relies on the option for a monitor that doesn't handle it.
	DisableSharedBinaryConfigAnnotation = "foundationdb.org/disable-shared-binary-config"

	// NodeAnnotation is an annotation key that specifies where a Pod is currently running on.
	// The information is fetched from Pod.Spec.NodeName of the Pod resource.
	NodeAnnotation = "foundationdb.org/current-node"

	// ImageTypeAnnotation is an annotation key that specifies the image type of the Pod.
	ImageTypeAnnotation = "foundationdb.org/image-type"

	// InPlaceImageUpdateAnnotation is an annotation key that persists the auxiliary containers
	// awaiting kubelet confirmation during an in-place image update.
	InPlaceImageUpdateAnnotation = "foundationdb.org/in-place-image-update"

	// FDBProcessGroupIDLabel represents the label that is used to represent a instance ID
	FDBProcessGroupIDLabel = "foundationdb.org/fdb-process-group-id"

	// FDBProcessClassLabel represents the label that is used to represent the process class
	FDBProcessClassLabel = "foundationdb.org/fdb-process-class"

	// FDBClusterLabel represents the label that is used to represent the cluster of an instance
	FDBClusterLabel = "foundationdb.org/fdb-cluster-name"

	// NodeSelectorNoScheduleLabel is a label used when adding node selectors to block scheduling.
	NodeSelectorNoScheduleLabel = "foundationdb.org/no-schedule-allowed"

	// FDBLocalityInstanceIDKey represents the key in the locality map that
	// holds the instance ID.
	FDBLocalityInstanceIDKey = "instance_id"

	// FDBLocalityZoneIDKey represents the key in the locality map that holds
	// the zone ID.
	FDBLocalityZoneIDKey = "zoneid"

	// FDBLocalityMachineIDKey represents the key in the locality map that holds
	// the machine ID.
	FDBLocalityMachineIDKey = "machineid"

	// FDBLocalityDCIDKey represents the key in the locality map that holds
	// the DC ID.
	FDBLocalityDCIDKey = "dcid"

	// FDBLocalityDNSNameKey represents the key in the locality map that holds
	// the DNS name for the pod.
	FDBLocalityDNSNameKey = "dns_name"

	// FDBLocalityProcessIDKey represents the key in the locality map that
	// holds the process ID.
	FDBLocalityProcessIDKey = "process_id"

	// FDBLocalityExclusionPrefix represents the exclusion prefix for locality based exclusions.
	FDBLocalityExclusionPrefix = "locality_instance_id"

	// FDBLocalityDataHallKey represents the key in the locality map that holds
	// the data hall.
	FDBLocalityDataHallKey = "data_hall"
)
