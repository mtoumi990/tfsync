package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TerraformStateSourceSpec defines the desired state of TerraformStateSource.
type TerraformStateSourceSpec struct {
	// StorageAccountName is the Azure Storage Account containing the state file.
	// +kubebuilder:validation:Required
	StorageAccountName string `json:"storageAccountName"`

	// ContainerName is the blob container for this customer (isolation boundary).
	// +kubebuilder:validation:Required
	ContainerName string `json:"containerName"`

	// BlobKey is the path to the Terraform state file within the container.
	// +kubebuilder:validation:Required
	BlobKey string `json:"blobKey"`

	// AuthMethod specifies how to authenticate to Azure Blob Storage.
	// +kubebuilder:validation:Enum=workloadIdentity;storageKey
	// +kubebuilder:default=workloadIdentity
	// +optional
	AuthMethod string `json:"authMethod,omitempty"`

	// StorageKeySecretRef references a Kubernetes Secret containing the storage account key.
	// Required when authMethod is "storageKey".
	// +optional
	StorageKeySecretRef *SecretKeyRef `json:"storageKeySecretRef,omitempty"`

	// TargetConfigMap specifies the ConfigMap to create/update with Terraform outputs.
	// +kubebuilder:validation:Required
	TargetConfigMap TargetConfigMap `json:"targetConfigMap"`

	// Interval is how often to reconcile (e.g. "5m", "1h").
	// +kubebuilder:default="5m"
	// +optional
	Interval string `json:"interval,omitempty"`

	// OutputFilter is a whitelist of Terraform output keys to include.
	// If empty, all outputs are included. Consider using ExcludeOutputs instead.
	// +optional
	OutputFilter []string `json:"outputFilter,omitempty"`

	// ExcludeOutputs is a blacklist of Terraform output keys to drop entirely.
	// These keys will not appear in the ConfigMap or Secret.
	// +optional
	ExcludeOutputs []string `json:"excludeOutputs,omitempty"`

	// SensitiveOutputsToSecret configures routing sensitive outputs to a Kubernetes Secret
	// instead of the ConfigMap. Keys listed here will be excluded from the ConfigMap.
	// +optional
	SensitiveOutputsToSecret *SensitiveOutputsToSecret `json:"sensitiveOutputsToSecret,omitempty"`
}

// SensitiveOutputsToSecret specifies which outputs to route to a Secret.
type SensitiveOutputsToSecret struct {
	// Name of the Secret to create/update.
	Name string `json:"name"`
	// Namespace of the Secret.
	Namespace string `json:"namespace"`
	// AutoDetect uses Terraform's sensitive flag to automatically route
	// outputs marked as sensitive to the Secret.
	// +optional
	AutoDetect bool `json:"autoDetect,omitempty"`
	// Keys lists additional terraform output keys to route to this Secret.
	// These keys will be excluded from the ConfigMap.
	// Combined with autoDetect keys if both are set.
	// +optional
	Keys []string `json:"keys,omitempty"`
}

// SecretKeyRef references a key within a Kubernetes Secret.
type SecretKeyRef struct {
	// Name of the Secret in the same namespace as the TerraformStateSource.
	Name string `json:"name"`
	// Key within the Secret data.
	Key string `json:"key"`
}

// TargetConfigMap identifies the ConfigMap to write.
type TargetConfigMap struct {
	// Name of the ConfigMap.
	Name string `json:"name"`
	// Namespace of the ConfigMap.
	Namespace string `json:"namespace"`
}

// TerraformStateSourceStatus defines the observed state of TerraformStateSource.
type TerraformStateSourceStatus struct {
	// Conditions represent the latest available observations of the resource's state.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// LastSyncedETag is the blob ETag at the last successful sync.
	// +optional
	LastSyncedETag string `json:"lastSyncedETag,omitempty"`

	// LastSyncedTime is the timestamp of the last successful sync.
	// +optional
	LastSyncedTime *metav1.Time `json:"lastSyncedTime,omitempty"`

	// OutputCount is the number of outputs written in the last sync.
	// +optional
	OutputCount int `json:"outputCount,omitempty"`

	// ObservedGeneration is the last observed generation of the resource.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Storage Account",type=string,JSONPath=`.spec.storageAccountName`
// +kubebuilder:printcolumn:name="Container",type=string,JSONPath=`.spec.containerName`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Outputs",type=integer,JSONPath=`.status.outputCount`
// +kubebuilder:printcolumn:name="Last Sync",type=date,JSONPath=`.status.lastSyncedTime`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// TerraformStateSource is the Schema for the terraformstatesources API.
type TerraformStateSource struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TerraformStateSourceSpec   `json:"spec,omitempty"`
	Status TerraformStateSourceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// TerraformStateSourceList contains a list of TerraformStateSource.
type TerraformStateSourceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TerraformStateSource `json:"items"`
}

func init() {
	SchemeBuilder.Register(&TerraformStateSource{}, &TerraformStateSourceList{})
}
