// Package v1alpha1 contains API Schema definitions for the tfstate v1alpha1 API group.
// +kubebuilder:object:generate=true
// +groupName=tfstate.sightmachine.io
package v1alpha1

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

var (
	GroupVersion = schema.GroupVersion{Group: "tfstate.sightmachine.io", Version: "v1alpha1"}

	SchemeBuilder = &scheme.Builder{GroupVersion: GroupVersion}

	AddToScheme = SchemeBuilder.AddToScheme
)
