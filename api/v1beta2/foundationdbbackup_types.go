/*
 * foundationdbbackup_types.go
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
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"k8s.io/utils/ptr"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=fdbbackup
// +kubebuilder:subresource:status
// +kubebuilder:metadata:annotations="foundationdb.org/release=v2.41.0"
// +kubebuilder:printcolumn:name="Generation",type="integer",JSONPath=".metadata.generation",description="Latest generation of the spec",priority=0
// +kubebuilder:printcolumn:name="Reconciled",type="integer",JSONPath=".status.generations.reconciled",description="Last reconciled generation of the spec",priority=0
// +kubebuilder:printcolumn:name="Restorable",type="boolean",JSONPath=".status.backupDetails.restorable",description="If the backup is restorable",priority=0
// +kubebuilder:printcolumn:name="Tag",type="string",JSONPath=".status.backupDetails.tag",description="The current backup tag",priority=0
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:storageversion
// +kubebuilder:ac:generate=true

// FoundationDBBackup is the Schema for the foundationdbbackups API
type FoundationDBBackup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FoundationDBBackupSpec   `json:"spec,omitempty"`
	Status FoundationDBBackupStatus `json:"status,omitempty"`
}

//+kubebuilder:object:root=true

// FoundationDBBackupList contains a list of FoundationDBBackup objects
type FoundationDBBackupList struct {
	metav1.TypeMeta `                     json:",inline"`
	metav1.ListMeta `                     json:"metadata,omitempty"`
	Items           []FoundationDBBackup `json:"items"`
}

// FoundationDBBackupSpec describes the desired state of the backup for a cluster.
type FoundationDBBackupSpec struct {
	// The version of FoundationDB that the backup agents should run.
	Version string `json:"version"`

	// The cluster this backup is for.
	ClusterName string `json:"clusterName"`

	// DataCenter defines the data center where these processes are running.
	DataCenter string `json:"dataCenter,omitempty"`

	// +kubebuilder:validation:Enum=Running;Stopped;Paused
	// The desired state of the backup.
	// The default is Running.
	BackupState BackupState `json:"backupState,omitempty"`

	// AgentCount defines the number of backup agents to run.
	// The default is run 2 agents.
	AgentCount *int `json:"agentCount,omitempty"`

	// The time window between new snapshots.
	// This is measured in seconds. The default is 864,000, or 10 days.
	SnapshotPeriodSeconds *int `json:"snapshotPeriodSeconds,omitempty"`

	// BackupDeploymentMetadata allows customizing labels and annotations on the
	// deployment for the backup agents.
	BackupDeploymentMetadata *metav1.ObjectMeta `json:"backupDeploymentMetadata,omitempty"`

	// PodTemplateSpec allows customizing the pod template for the backup
	// agents.
	PodTemplateSpec *corev1.PodTemplateSpec `json:"podTemplateSpec,omitempty"`

	// CustomParameters defines additional parameters to pass to the backup
	// agents.
	CustomParameters FoundationDBCustomParameters `json:"customParameters,omitempty"`

	// This setting defines if a user provided image can have it's own tag
	// rather than getting the provided version appended.
	// You have to ensure that the specified version in the Spec is compatible
	// with the given version in your custom image.
	// +kubebuilder:default:=false
	// Deprecated: use ImageConfigs instead.
	AllowTagOverride *bool `json:"allowTagOverride,omitempty"`

	// This is the configuration of the target blobstore for this backup.
	BlobStoreConfiguration *BlobStoreConfiguration `json:"blobStoreConfiguration,omitempty"`

	// The path to the encryption key used to encrypt the backup. This feature is only supported in FDB versions 7.4.6
	// or newer. Older versions will not use this flag.
	// +kubebuilder:validation:MaxLength=4096
	EncryptionKeyPath string `json:"encryptionKeyPath,omitempty"`

	// MainContainer defines customization for the foundationdb container.
	// Note: The enableTls setting is ignored for backup agents - use TLS environment variables instead.
	MainContainer ContainerOverrides `json:"mainContainer,omitempty"`

	// SidecarContainer defines customization for the
	// foundationdb-kubernetes-sidecar container.
	SidecarContainer ContainerOverrides `json:"sidecarContainer,omitempty"`

	// ImageType defines the image type that should be used for the FoundationDBCluster deployment. When the type
	// is set to "unified" the deployment will use the new fdb-kubernetes-monitor. Otherwise the main container and
	// the sidecar container will use different images.
	// Default: split
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum=split;unified
	// +kubebuilder:default:=split
	ImageType *ImageType `json:"imageType,omitempty"`

	// BackupType defines the backup type that should be used for the backup. When the BackupType is set to
	// BackupTypePartitionedLog, it's expected that the FoundationDBCluster creates and manages the additional
	// backup worker processes. A migration to a different backup type is not yet supported in the operator.
	// Default: "backup_agent".
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum=backup_agent;partitioned_log;unmanaged
	// +kubebuilder:default:=backup_agent
	BackupType *BackupType `json:"backupType,omitempty"`

	// DeletionPolicy defines the deletion policy for this backup. The BackupDeletionPolicy defines the actions
	// that should be taken when the FoundationDBBackup resource has a deletion timestamp.
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum=noop;stop;cleanup
	// +kubebuilder:default:=noop
	DeletionPolicy *BackupDeletionPolicy `json:"deletionPolicy,omitempty"`

	// BackupMode defines the backup mode that should be used for the backup. When the BackupMode is set to
	// BackupModeOneTime, the backup will create a single snapshot and then stop. When set to BackupModeContinuous,
	// the backup will run continuously, creating snapshots at regular intervals defined by SnapshotPeriodSeconds.
	// Default: "Continuous".
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum=continuous;oneTime
	// +kubebuilder:default:=continuous
	BackupMode *BackupMode `json:"backupMode,omitempty"`

	// Tag defines the backup tag that should be used. Using different tags allows to have multiple backups
	// for the same cluster.
	// Default: "default".
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="BackupTag is immutable"
	Tag *BackupTag `json:"tag,omitempty"`
}

// BackupTag defines the backup tag that should be used for the backup.
// +kubebuilder:validation:MaxLength=64
type BackupTag string

// BackupType defines the backup type that should be used for the backup.
// +kubebuilder:validation:MaxLength=64
type BackupType string

const (
	// BackupTypeDefault refers to the current default backup type with additional backup agents.
	BackupTypeDefault BackupType = "backup_agent"

	// BackupTypePartitionedLog refers to the new partitioned log backup system, see
	// https://github.com/apple/foundationdb/blob/main/design/backup_v2_partitioned_logs.md.
	BackupTypePartitionedLog BackupType = "partitioned_log"

	// BackupTypeUnmanaged is a special backup type. If this backup type is used the operator will only manage
	// the backup agent pods but not manage the actual backup.
	BackupTypeUnmanaged BackupType = "unmanaged"

	// DefaultBackupTagBackupTag represents the "default" tag for backups.
	DefaultBackupTagBackupTag = "default"
)

// BackupDeletionPolicy defines the deletion policy when the backup is deleted.
// +kubebuilder:validation:MaxLength=64
type BackupDeletionPolicy string

const (
	// BackupDeletionPolicyNoop is the default deletion policy. The noop deletion policy keeps the backup and
	// will not delete the data in the blobstore.
	BackupDeletionPolicyNoop BackupDeletionPolicy = "noop"

	// BackupDeletionPolicyStop will stop the backup but keep the backup data.
	BackupDeletionPolicyStop BackupDeletionPolicy = "stop"

	// BackupDeletionPolicyCleanup will delete the backup data in the blobstore when the backup is deleted.
	BackupDeletionPolicyCleanup BackupDeletionPolicy = "cleanup"
)

// BackupMode defines the mode of backup operation.
// +kubebuilder:validation:MaxLength=64
type BackupMode string

const (
	// BackupModeContinuous indicates that the backup should run continuously, taking snapshots at regular intervals.
	BackupModeContinuous BackupMode = "continuous"

	// BackupModeOneTime indicates that the backup should create a single snapshot and then stop.
	BackupModeOneTime BackupMode = "oneTime"
)

// FoundationDBBackupStatus describes the current status of the backup for a cluster.
type FoundationDBBackupStatus struct {
	// AgentCount provides the number of agents that are up-to-date, ready,
	// and not terminated.
	AgentCount int `json:"agentCount,omitempty"`

	// DeploymentConfigured indicates whether the deployment is correctly
	// configured.
	DeploymentConfigured bool `json:"deploymentConfigured,omitempty"`

	// BackupDetails provides information about the state of the backup in the
	// cluster.
	BackupDetails *FoundationDBBackupStatusBackupDetails `json:"backupDetails,omitempty"`

	// Generations provides information about the latest generation to be
	// reconciled, or to reach other stages in reconciliation.
	Generations BackupGenerationStatus `json:"generations,omitempty"`
}

// FoundationDBBackupStatusBackupDetails provides information about the state
// of the backup in the cluster.
type FoundationDBBackupStatusBackupDetails struct {
	URL                   string `json:"url,omitempty"`
	Running               bool   `json:"running,omitempty"`
	Paused                bool   `json:"paused,omitempty"`
	SnapshotPeriodSeconds int    `json:"snapshotTime,omitempty"`
	Restorable            bool   `json:"restorable,omitempty"`
	Tag                   string `json:"tag,omitempty"`

	// LatestRestorableVersion is the most recent FDB version that this backup
	// can currently be restored to.
	LatestRestorableVersion *int64 `json:"latestRestorableVersion,omitempty"`

	// LastRestorableVersionUpdateTime is the last time the LatestRestorableVersion
	// advanced, i.e. the last time a new restorable point was recorded for this
	// backup. This can be used to estimate the recovery point objective (RPO) of
	// the backup.
	LastRestorableVersionUpdateTime *metav1.Time `json:"lastRestorableVersionUpdateTime,omitempty"`
}

// BackupGenerationStatus stores information on which generations have reached
// different stages in reconciliation for the backup.
type BackupGenerationStatus struct {
	// Reconciled provides the last generation that was fully reconciled.
	Reconciled int64 `json:"reconciled,omitempty"`

	// NeedsBackupAgentUpdate provides the last generation that could not
	// complete reconciliation because the backup agent deployment needs to be
	// updated.
	NeedsBackupAgentUpdate int64 `json:"needsBackupAgentUpdate,omitempty"`

	// NeedsBackupStart provides the last generation that could not complete
	// reconciliation because we need to start a backup.
	NeedsBackupStart int64 `json:"needsBackupStart,omitempty"`

	// NeedsBackupStart provides the last generation that could not complete
	// reconciliation because we need to stop a backup.
	NeedsBackupStop int64 `json:"needsBackupStop,omitempty"`

	// NeedsBackupPauseToggle provides the last generation that needs to have
	// a backup paused or resumed.
	NeedsBackupPauseToggle int64 `json:"needsBackupPauseToggle,omitempty"`

	// NeedsBackupReconfiguration provides the last generation that could not
	// complete reconciliation because we need to modify backup parameters.
	NeedsBackupReconfiguration int64 `json:"needsBackupModification,omitempty"`
}

// BackupState defines the desired state of a backup
type BackupState string

const (
	// BackupStateRunning defines the running state
	BackupStateRunning BackupState = "Running"
	// BackupStatePaused defines the paused state
	BackupStatePaused BackupState = "Paused"
	// BackupStateStopped defines the stopped state
	BackupStateStopped BackupState = "Stopped"
)

// URLParameter defines a single URL parameter to pass to the blobstore.
// +kubebuilder:validation:MaxLength=1024
type URLParameter string

// BlobStoreConfiguration describes the blob store configuration.
type BlobStoreConfiguration struct {
	// The name for the backup.
	// If empty defaults to .metadata.name.
	// +kubebuilder:validation:MaxLength=1024
	BackupName string `json:"backupName,omitempty"`

	// The account name to use with the backup destination.
	// If no port is included, it will default to 443,
	// or 80 if secure_connection URL Parameter is set to 0.
	// +kubebuilder:validation:MaxLength=100
	// +kubebuilder:validation:Required
	AccountName string `json:"accountName"`

	// The backup bucket to write to.
	// The default is "fdb-backups".
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=63
	Bucket string `json:"bucket,omitempty"`

	// Additional URL parameters passed to the blobstore URL.
	// See: https://apple.github.io/foundationdb/backups.html#backup-urls
	// +kubebuilder:validation:MaxItems=100
	URLParameters []URLParameter `json:"urlParameters,omitempty"`
}

// ShouldRun determines whether a backup should be running.
func (backup *FoundationDBBackup) ShouldRun() bool {
	// For one-time backups, don't run if already completed
	backupDetails := backup.Status.BackupDetails
	if backup.GetBackupMode() == BackupModeOneTime && backupDetails != nil &&
		backupDetails.Restorable {
		return false
	}

	return backup.Spec.BackupState == "" || backup.Spec.BackupState == BackupStateRunning ||
		backup.Spec.BackupState == BackupStatePaused
}

// ShouldBePaused determines whether the backups should be paused.
func (backup *FoundationDBBackup) ShouldBePaused() bool {
	return backup.Spec.BackupState == BackupStatePaused
}

// Bucket gets the bucket this backup will use.
// This will fill in a default value if the bucket in the spec is empty.
func (backup *FoundationDBBackup) Bucket() string {
	if backup.Spec.BlobStoreConfiguration == nil {
		return "fdb-backups"
	}

	return backup.Spec.BlobStoreConfiguration.BucketName()
}

// BackupName gets the name of the backup in the destination.
// This will fill in a default value if the backup name in the spec is empty.
func (backup *FoundationDBBackup) BackupName() string {
	if backup.Spec.BlobStoreConfiguration == nil ||
		backup.Spec.BlobStoreConfiguration.BackupName == "" {
		return backup.Name
	}

	return backup.Spec.BlobStoreConfiguration.BackupName
}

// BackupURL gets the destination url of the backup.
func (backup *FoundationDBBackup) BackupURL() (string, error) {
	return backup.Spec.BlobStoreConfiguration.getURL(backup.BackupName(), backup.Bucket())
}

// BaseURL returns the base URL. This a shortened Backup URL which looks just like a Backup URL but without
// the backup <name> so that the list command will discover and list all the backups in the bucket.
func (backup *FoundationDBBackup) BaseURL() (string, error) {
	return backup.Spec.BlobStoreConfiguration.getURL("", backup.Bucket())
}

// SnapshotPeriodSeconds gets the period between snapshots for a backup.
func (backup *FoundationDBBackup) SnapshotPeriodSeconds() int {
	return ptr.Deref(backup.Spec.SnapshotPeriodSeconds, 864000)
}

// FoundationDBBackupDescribe represents the JSON output of the `fdbbackup describe` command.
type FoundationDBBackupDescribe struct {
	// SchemaVersion is the version of the backup metadata schema.
	SchemaVersion *string `json:"SchemaVersion,omitempty"`

	// URL is the backup destination being described.
	URL *string `json:"URL,omitempty"`

	// Restorable indicates whether the backup is in a valid state
	// and can be used to restore a database.
	Restorable *bool `json:"Restorable,omitempty"`

	// Partitioned indicates if the partitioned_log backup system is used. Removed in 7.4.7.
	// Deprecated: use MutationLogType instead.
	Partitioned *bool `json:"Partitioned,omitempty"`

	// MutationLogType indicates the MutationLogType that was used for the backup.
	MutationLogType *string `json:"MutationLogType,omitempty"`

	// FileLevelEncryption indicates whether file-level encryption
	// is enabled for the backup data.
	FileLevelEncryption *bool `json:"FileLevelEncryption,omitempty"`

	// TotalSnapshotBytes is the total size in bytes of all snapshot files in
	// the backup destination. Drops to zero once every snapshot covering the
	// live restorable range has been expired.
	TotalSnapshotBytes *int64 `json:"TotalSnapshotBytes,omitempty"`

	// MaxLogEnd represents the maximum log end that is present in this backup.
	MaxLogEnd *FoundationDBBackupDescribeVersionInfo `json:"MaxLogEnd,omitempty"`
}

// FoundationDBBackupDescribeVersionInfo contains the version information for the various describe version information.
type FoundationDBBackupDescribeVersionInfo struct {
	// Version represents the internal FDB version (epoch).
	Version *uint64 `json:"Version,omitempty"`
	// RelativeDays represents the relative days as a floating number.
	RelativeDays *float64 `json:"RelativeDays,omitempty"`
}

// FoundationDBLiveBackupStatus describes the live status of the backup for a
// cluster, as provided by the backup status command.
type FoundationDBLiveBackupStatus struct {
	// DestinationURL provides the URL that the backup is being written to.
	DestinationURL string `json:"DestinationURL,omitempty"`

	// SnapshotIntervalSeconds provides the interval of the snapshots.
	SnapshotIntervalSeconds int `json:"SnapshotIntervalSeconds,omitempty"`

	// Status provides the current state of the backup.
	Status FoundationDBLiveBackupStatusState `json:"Status,omitempty"`

	// BackupAgentsPaused describes whether the backup agents are paused.
	BackupAgentsPaused bool `json:"BackupAgentsPaused,omitempty"`

	// Restorable if true, the backup can be restored
	Restorable *bool `json:"Restorable,omitempty"`

	// LatestRestorablePoint contains information about the latest restorable point if any exists.
	LatestRestorablePoint *LatestRestorablePoint `json:"LatestRestorablePoint,omitempty"`

	// UID is the unique identifier of the backup.
	UID *string `json:"UID,omitempty"`

	// Tag is the tag of the backup.
	Tag *string `json:"Tag,omitempty"`
}

// FoundationDBLiveBackupStatusState provides the state of a backup in the
// backup status.
type FoundationDBLiveBackupStatusState struct {
	// Name is the name of the backup state.
	Name string `json:"Name,omitempty"`

	// Running determines whether the backup is currently running.
	Running bool `json:"Running,omitempty"`

	// Completed determines whether the backup has completed.
	Completed bool `json:"Completed,omitempty"`
}

// LatestRestorablePoint contains information about the latest restorable point if any exists.
type LatestRestorablePoint struct {
	// Version is the version that can be restored to.
	Version *uint64 `json:"Version,omitempty"`
}

// GetDesiredAgentCount determines how many backup agents we should run
// for a cluster.
func (backup *FoundationDBBackup) GetDesiredAgentCount() int {
	return ptr.Deref(backup.Spec.AgentCount, 2)
}

// NeedsBackupReconfiguration determines if the backup needs to be reconfigured.
func (backup *FoundationDBBackup) NeedsBackupReconfiguration() bool {
	// If the backup is not running we don't have to modify it.
	if backup.Status.BackupDetails == nil || !backup.Status.BackupDetails.Running {
		return false
	}

	// The modify command is only supported for continuous backups, so a one-time backup can never be reconfigured.
	// Reporting it as needing reconfiguration would prevent the backup from ever being reconciled.
	if backup.GetBackupMode() != BackupModeContinuous {
		return false
	}

	hasSnapshotSecondsChanged := backup.SnapshotPeriodSeconds() != backup.Status.BackupDetails.SnapshotPeriodSeconds
	currentBackupURL, err := backup.BackupURL()
	// In case that the backup URL cannot be parsed, we opt to return false here to not cause a constant reconfiguration
	// of the backup.
	if err != nil {
		return false
	}

	return hasSnapshotSecondsChanged || currentBackupURL != backup.Status.BackupDetails.URL
}

// CheckReconciliation compares the spec and the status to determine if
// reconciliation is complete.
func (backup *FoundationDBBackup) CheckReconciliation() (bool, error) {
	var reconciled = true

	desiredAgentCount := backup.GetDesiredAgentCount()
	if backup.Status.AgentCount != desiredAgentCount || !backup.Status.DeploymentConfigured {
		backup.Status.Generations.NeedsBackupAgentUpdate = backup.Generation
		reconciled = false
	}

	// Only check the backup state if the operator should manage the backups.
	if backup.GetBackupType() != BackupTypeUnmanaged {
		isRunning := backup.Status.BackupDetails != nil && backup.Status.BackupDetails.Running
		isPaused := backup.Status.BackupDetails != nil && backup.Status.BackupDetails.Paused

		if backup.ShouldRun() && !isRunning {
			backup.Status.Generations.NeedsBackupStart = backup.Generation
			reconciled = false
		}

		if !backup.ShouldRun() && isRunning {
			backup.Status.Generations.NeedsBackupStop = backup.Generation
			reconciled = false
		}

		if backup.ShouldBePaused() != isPaused {
			backup.Status.Generations.NeedsBackupPauseToggle = backup.Generation
			reconciled = false
		}

		if isRunning && backup.NeedsBackupReconfiguration() {
			backup.Status.Generations.NeedsBackupReconfiguration = backup.Generation
			reconciled = false
		}
	}

	if reconciled {
		backup.Status.Generations = BackupGenerationStatus{
			Reconciled: backup.Generation,
		}
	}

	return reconciled, nil
}

// GetBackupType returns the backup type for the backup.
func (backup *FoundationDBBackup) GetBackupType() BackupType {
	return ptr.Deref(backup.Spec.BackupType, BackupTypeDefault)
}

// GetAllowTagOverride returns the bool value for AllowTagOverride
func (foundationDBBackupSpec *FoundationDBBackupSpec) GetAllowTagOverride() bool {
	return ptr.Deref(foundationDBBackupSpec.AllowTagOverride, false)
}

// GetEncryptionKey returns the encryption key path if the current version supports encrypted backups.
func (backup *FoundationDBBackup) GetEncryptionKey() (string, error) {
	fdbVersion, err := ParseFdbVersion(backup.Spec.Version)
	if err != nil {
		return "", err
	}

	if !fdbVersion.SupportsBackupEncryption() {
		return "", nil
	}

	return backup.Spec.EncryptionKeyPath, nil
}

// GetDeletionPolicy will return the deletion policy for this backup.
func (backup *FoundationDBBackup) GetDeletionPolicy() BackupDeletionPolicy {
	return ptr.Deref(backup.Spec.DeletionPolicy, BackupDeletionPolicyNoop)
}

// GetBackupMode will return the backup mode for this backup.
func (backup *FoundationDBBackup) GetBackupMode() BackupMode {
	return ptr.Deref(backup.Spec.BackupMode, BackupModeContinuous)
}

// UseUnifiedImage returns true if the unified image should be used.
func (backup *FoundationDBBackup) UseUnifiedImage() bool {
	return ptr.Deref(backup.Spec.ImageType, ImageTypeUnified) == ImageTypeUnified
}

// GetBackupTag returns the backup tag for this backup.
func (backup *FoundationDBBackup) GetBackupTag() BackupTag {
	return ptr.Deref(backup.Spec.Tag, DefaultBackupTagBackupTag)
}

// Validate checks if all settings in the FoundationDBBackup are valid, if not an error will be returned.
// If multiple issues are found all of them will be returned in a single error.
func (backup *FoundationDBBackup) Validate(allowedPodModifications *AllowedPodModifications) error {
	var validations []string

	if backup.Spec.BlobStoreConfiguration == nil {
		if backup.GetBackupType() != BackupTypeUnmanaged {
			validations = append(
				validations,
				"blobStoreConfiguration must be set for managed backups",
			)
		}
	} else if slices.ContainsFunc(backup.Spec.BlobStoreConfiguration.URLParameters, func(param URLParameter) bool {
		return strings.HasPrefix(string(param), "bucket=")
	}) {
		validations = append(
			validations,
			"the bucket must be set with the bucket field, it cannot be set in the URL parameters",
		)
	}

	if backup.Spec.PodTemplateSpec != nil {
		err := PodSpecIsSanitized(&backup.Spec.PodTemplateSpec.Spec, allowedPodModifications)
		if err != nil {
			validations = append(
				validations,
				fmt.Sprintf(
					"Forbidden PodSpec: %s",
					err,
				),
			)
		}
	}

	if len(validations) == 0 {
		return nil
	}

	return errors.New(strings.Join(validations, ", "))
}

// parseAccountName will parse the accountName and return a *url.URL for the getURL method.
func parseAccountName(accountName string) (*url.URL, error) {
	accountParts := strings.SplitN(accountName, "@", 2)
	if len(accountParts) < 2 {
		return nil, fmt.Errorf(
			"account must be in the format [<api_key>][:<secret>[:<security_token>]]@<hostname>[:<port>]",
		)
	}

	backupURL := &url.URL{
		Scheme: "blobstore",
		Host:   accountParts[1],
	}

	parts := strings.SplitN(accountParts[0], ":", 2)
	if len(parts) < 2 {
		backupURL.User = url.User(parts[0])
	} else {
		backupURL.User = url.UserPassword(parts[0], parts[1])
	}

	return backupURL, nil
}

// getURL returns the blobstore URL for the specific configuration
func (configuration *BlobStoreConfiguration) getURL(backup string, bucket string) (string, error) {
	if configuration == nil {
		return "", fmt.Errorf("blobStoreConfiguration is missing for backup")
	}

	if configuration.AccountName == "" {
		return "", fmt.Errorf("account configuration is missing for backup")
	}

	backupURL, err := parseAccountName(configuration.AccountName)
	if err != nil {
		return "", err
	}
	backupURL.Path = backup

	// FoundationDB doesn't URL-decode the query values (e.g. for custom headers like
	// header=x-amz-storage-class:STANDARD_IA) and reports the URL verbatim in its status, so the query must not be
	// percent-encoded.
	parsed := configuration.parseURLParameters()
	if _, hasBucket := parsed.values["bucket"]; hasBucket {
		return "", fmt.Errorf(
			"the bucket must be set with the bucket field, it cannot be set in the URL parameters",
		)
	}
	parsed.values["bucket"] = []string{bucket}

	keys := make([]string, 0, len(parsed.values))
	for key := range parsed.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	defaultPort := 443
	queryParts := make([]string, 0, len(keys))
	for _, key := range keys {
		for _, value := range parsed.values[key] {
			if strings.ContainsAny(value, "&# \t\r\n") {
				return "", fmt.Errorf(
					"value of URL parameter %q contains an unsupported character (one of '&', '#' or whitespace)",
					key,
				)
			}

			queryParts = append(queryParts, key+"="+value)
		}

		// check if default port should be 80 instead of 443; see https://apple.github.io/foundationdb/backups.html#backup-urls
		if (key == "sc" || key == "secure_connection") && parsed.values[key][0] == "0" {
			defaultPort = 80
		}
	}

	backupURL.RawQuery = strings.Join(queryParts, "&")
	// Set the default port if absent.
	if backupURL.Port() == "" {
		backupURL.Host = fmt.Sprintf("%s:%d", backupURL.Host, defaultPort)
	}

	return backupURL.String(), nil
}

// repeatableURLParameter is the only URL parameter that FDB accepts multiple times: every header=<name>:<value> is
// parsed separately and values of the same header name are joined with a comma.
const repeatableURLParameter = "header"

// parsedURLParameters is the result of parsing the URL parameters of a blob store configuration.
type parsedURLParameters struct {
	// values contains the values per key. The header key keeps all values in the order they were set, for all other
	// keys only the last value is kept.
	values map[string][]string
	// duplicated contains the sorted keys that are set more than once, the header key is never reported.
	duplicated []string
	// malformed contains the parameters that are not in the key=value format.
	malformed []string
}

// parseURLParameters parses the URL parameters in a single pass.
func (configuration *BlobStoreConfiguration) parseURLParameters() parsedURLParameters {
	parsed := parsedURLParameters{
		values: make(map[string][]string, len(configuration.URLParameters)),
	}
	for _, param := range configuration.URLParameters {
		key, value, found := strings.Cut(string(param), "=")
		if !found {
			parsed.malformed = append(parsed.malformed, string(param))

			continue
		}

		if key == repeatableURLParameter {
			parsed.values[key] = append(parsed.values[key], value)

			continue
		}

		if _, exists := parsed.values[key]; exists && !slices.Contains(parsed.duplicated, key) {
			parsed.duplicated = append(parsed.duplicated, key)
		}
		parsed.values[key] = []string{value}
	}
	sort.Strings(parsed.duplicated)

	return parsed
}

// InvalidURLParameters returns the keys that are set more than once in the URL parameters (sorted) and the parameters
// that are not in the key=value format. Only the last value of a duplicated key is used and malformed parameters are
// ignored when the backup URL is generated. The header parameter can be repeated and is therefore never reported as
// duplicated.
func (configuration *BlobStoreConfiguration) InvalidURLParameters() (duplicated []string, malformed []string) {
	parsed := configuration.parseURLParameters()

	return parsed.duplicated, parsed.malformed
}

// BucketName gets the bucket this backup will use.
// This will fill in a default value if the bucket in the spec is empty.
func (configuration *BlobStoreConfiguration) BucketName() string {
	if configuration.Bucket != "" {
		return configuration.Bucket
	}

	return "fdb-backups"
}

func init() {
	SchemeBuilder.Register(&FoundationDBBackup{}, &FoundationDBBackupList{})
}
