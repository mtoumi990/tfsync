package controller

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	tfstatev1alpha1 "github.com/sightmachine/terraform-state-bridge/api/v1alpha1"
	"github.com/sightmachine/terraform-state-bridge/internal/azure"
)

var sampleStateJSON = `{
	"version": 4,
	"terraform_version": "1.5.0",
	"outputs": {
		"cluster_name": {"value": "aks-prod", "type": "string"},
		"resource_group": {"value": "rg-prod", "type": "string"},
		"location": {"value": "eastus2", "type": "string"}
	}
}`

type mockBlobReader struct {
	props azure.BlobProperties
	body  string
	err   error
}

func (m *mockBlobReader) GetProperties(_ context.Context, _, _ string) (azure.BlobProperties, error) {
	return m.props, m.err
}

func (m *mockBlobReader) DownloadBlob(_ context.Context, _, _ string) (io.ReadCloser, error) {
	if m.err != nil {
		return nil, m.err
	}
	return io.NopCloser(strings.NewReader(m.body)), nil
}

func newScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	_ = corev1.AddToScheme(s)
	_ = tfstatev1alpha1.AddToScheme(s)
	return s
}

func TestReconcile_SuccessfulSync(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			AuthMethod:         "workloadIdentity",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
			Interval: "5m",
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1", LastModified: time.Now()},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	result, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RequeueAfter != 5*time.Minute {
		t.Errorf("requeue after = %v, want 5m", result.RequeueAfter)
	}

	// Verify ConfigMap was created
	var cm corev1.ConfigMap
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-vars", Namespace: "default"}, &cm); err != nil {
		t.Fatalf("configmap not created: %v", err)
	}
	if cm.Data["cluster_name"] != "aks-prod" {
		t.Errorf("cluster_name = %q, want %q", cm.Data["cluster_name"], "aks-prod")
	}
	if cm.Data["resource_group"] != "rg-prod" {
		t.Errorf("resource_group = %q, want %q", cm.Data["resource_group"], "rg-prod")
	}

	// Verify status was updated
	var updated tfstatev1alpha1.TerraformStateSource
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "test-source", Namespace: "default"}, &updated); err != nil {
		t.Fatalf("failed to get updated source: %v", err)
	}
	if updated.Status.LastSyncedETag != "etag-1" {
		t.Errorf("lastSyncedETag = %q, want %q", updated.Status.LastSyncedETag, "etag-1")
	}
	if updated.Status.OutputCount != 3 {
		t.Errorf("outputCount = %d, want 3", updated.Status.OutputCount)
	}
}

func TestReconcile_ETagUnchanged(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
		},
		Status: tfstatev1alpha1.TerraformStateSourceStatus{
			LastSyncedETag:     "etag-1",
			ObservedGeneration: 1,
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1"},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	result, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RequeueAfter != 5*time.Minute {
		t.Errorf("should requeue after interval")
	}

	// ConfigMap should NOT have been created since etag unchanged
	var cm corev1.ConfigMap
	err = fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-vars", Namespace: "default"}, &cm)
	if err == nil {
		t.Error("configmap should not have been created when etag unchanged")
	}
}

func TestReconcile_BlobAccessError(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		err: fmt.Errorf("403 forbidden"),
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err == nil {
		t.Fatal("expected error from blob access")
	}

	// Verify status condition
	var updated tfstatev1alpha1.TerraformStateSource
	_ = fakeClient.Get(context.Background(), types.NamespacedName{Name: "test-source", Namespace: "default"}, &updated)
	if len(updated.Status.Conditions) == 0 {
		t.Fatal("expected status condition to be set")
	}
	if updated.Status.Conditions[0].Reason != "BlobAccessError" {
		t.Errorf("reason = %q, want BlobAccessError", updated.Status.Conditions[0].Reason)
	}
}

func TestReconcile_StorageKeyFromSecret(t *testing.T) {
	scheme := newScheme()

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "azure-key",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"access-key": []byte("my-storage-key"),
		},
	}

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			AuthMethod:         "storageKey",
			StorageKeySecretRef: &tfstatev1alpha1.SecretKeyRef{
				Name: "azure-key",
				Key:  "access-key",
			},
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source, secret).
		WithStatusSubresource(source).
		Build()

	var capturedKey string
	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1"},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, key string) (azure.BlobReader, error) {
			capturedKey = key
			return mock, nil
		},
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedKey != "my-storage-key" {
		t.Errorf("storage key = %q, want %q", capturedKey, "my-storage-key")
	}
}

func TestReconcile_OutputFilter(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
			OutputFilter: []string{"cluster_name"},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1"},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var cm corev1.ConfigMap
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-vars", Namespace: "default"}, &cm); err != nil {
		t.Fatalf("configmap not created: %v", err)
	}
	if len(cm.Data) != 1 {
		t.Errorf("configmap has %d keys, want 1", len(cm.Data))
	}
	if cm.Data["cluster_name"] != "aks-prod" {
		t.Errorf("cluster_name = %q, want %q", cm.Data["cluster_name"], "aks-prod")
	}
}

func TestReconcile_NotFound(t *testing.T) {
	scheme := newScheme()

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		Build()

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "nonexistent", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RequeueAfter != 0 {
		t.Error("should not requeue for deleted resource")
	}
}

func TestReconcile_SensitiveOutputsToSecret(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
			SensitiveOutputsToSecret: &tfstatev1alpha1.SensitiveOutputsToSecret{
				Name:      "cluster-secrets",
				Namespace: "default",
				Keys:      []string{"resource_group"},
			},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1"},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify ConfigMap has only non-sensitive keys
	var cm corev1.ConfigMap
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-vars", Namespace: "default"}, &cm); err != nil {
		t.Fatalf("configmap not created: %v", err)
	}
	if _, exists := cm.Data["resource_group"]; exists {
		t.Error("configmap should not contain sensitive key 'resource_group'")
	}
	if cm.Data["cluster_name"] != "aks-prod" {
		t.Errorf("cluster_name = %q, want %q", cm.Data["cluster_name"], "aks-prod")
	}
	if len(cm.Data) != 2 {
		t.Errorf("configmap has %d keys, want 2 (cluster_name, location)", len(cm.Data))
	}

	// Verify Secret has sensitive keys
	var secret corev1.Secret
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-secrets", Namespace: "default"}, &secret); err != nil {
		t.Fatalf("secret not created: %v", err)
	}
	if string(secret.Data["resource_group"]) != "rg-prod" {
		t.Errorf("secret resource_group = %q, want %q", string(secret.Data["resource_group"]), "rg-prod")
	}
	if len(secret.Data) != 1 {
		t.Errorf("secret has %d keys, want 1", len(secret.Data))
	}

	// Verify labels on secret
	if secret.Labels["app.kubernetes.io/managed-by"] != "terraform-state-bridge" {
		t.Errorf("secret managed-by label = %q", secret.Labels["app.kubernetes.io/managed-by"])
	}

	// Verify status message mentions both
	var updated tfstatev1alpha1.TerraformStateSource
	_ = fakeClient.Get(context.Background(), types.NamespacedName{Name: "test-source", Namespace: "default"}, &updated)
	if len(updated.Status.Conditions) == 0 {
		t.Fatal("expected status condition")
	}
	if updated.Status.Conditions[0].Reason != "Synced" {
		t.Errorf("reason = %q, want Synced", updated.Status.Conditions[0].Reason)
	}
}

func TestReconcile_WithoutSensitiveOutputs(t *testing.T) {
	// Verify that when sensitiveOutputsToSecret is nil, all outputs go to ConfigMap (existing behavior)
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
			// No SensitiveOutputsToSecret set
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	mock := &mockBlobReader{
		props: azure.BlobProperties{ETag: "etag-1"},
		body:  sampleStateJSON,
	}

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
		BlobReaderFactory: func(_, _, _ string) (azure.BlobReader, error) {
			return mock, nil
		},
	}

	_, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// All 3 outputs should be in ConfigMap
	var cm corev1.ConfigMap
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Name: "cluster-vars", Namespace: "default"}, &cm); err != nil {
		t.Fatalf("configmap not created: %v", err)
	}
	if len(cm.Data) != 3 {
		t.Errorf("configmap has %d keys, want 3", len(cm.Data))
	}
}

func TestReconcile_SecretNotFound(t *testing.T) {
	scheme := newScheme()

	source := &tfstatev1alpha1.TerraformStateSource{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-source",
			Namespace:  "default",
			Generation: 1,
		},
		Spec: tfstatev1alpha1.TerraformStateSourceSpec{
			StorageAccountName: "teststorage",
			ContainerName:      "customer-a",
			BlobKey:            "terraform.tfstate",
			AuthMethod:         "storageKey",
			StorageKeySecretRef: &tfstatev1alpha1.SecretKeyRef{
				Name: "missing-secret",
				Key:  "key",
			},
			TargetConfigMap: tfstatev1alpha1.TargetConfigMap{
				Name:      "cluster-vars",
				Namespace: "default",
			},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(source).
		WithStatusSubresource(source).
		Build()

	r := &TerraformStateSourceReconciler{
		Client: fakeClient,
		Scheme: scheme,
	}

	result, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "test-source", Namespace: "default"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RequeueAfter != 5*time.Minute {
		t.Errorf("should requeue after interval for secret not found")
	}

	var updated tfstatev1alpha1.TerraformStateSource
	_ = fakeClient.Get(context.Background(), types.NamespacedName{Name: "test-source", Namespace: "default"}, &updated)
	if len(updated.Status.Conditions) == 0 {
		t.Fatal("expected status condition")
	}
	if updated.Status.Conditions[0].Reason != "SecretNotFound" {
		t.Errorf("reason = %q, want SecretNotFound", updated.Status.Conditions[0].Reason)
	}
}
