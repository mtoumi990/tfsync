package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	tfstatev1alpha1 "github.com/sightmachine/terraform-state-bridge/api/v1alpha1"
	"github.com/sightmachine/terraform-state-bridge/internal/azure"
	"github.com/sightmachine/terraform-state-bridge/internal/tfstate"
)

const fieldManager = "terraform-state-bridge"

// BlobReaderFactory creates a BlobReader from spec parameters. Replaceable for testing.
type BlobReaderFactory func(storageAccountName, authMethod, storageKey string) (azure.BlobReader, error)

// TerraformStateSourceReconciler reconciles TerraformStateSource objects.
type TerraformStateSourceReconciler struct {
	client.Client
	Scheme            *runtime.Scheme
	BlobReaderFactory BlobReaderFactory
}

// +kubebuilder:rbac:groups=tfstate.sightmachine.io,resources=terraformstatesources,verbs=get;list;watch
// +kubebuilder:rbac:groups=tfstate.sightmachine.io,resources=terraformstatesources/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=tfstate.sightmachine.io,resources=terraformstatesources/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;create;update;patch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;create;update;patch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

func (r *TerraformStateSourceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// 1. Fetch the CR
	var source tfstatev1alpha1.TerraformStateSource
	if err := r.Get(ctx, req.NamespacedName, &source); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// Parse interval
	interval := 5 * time.Minute
	if source.Spec.Interval != "" {
		parsed, err := time.ParseDuration(source.Spec.Interval)
		if err != nil {
			logger.Error(err, "invalid interval, using default 5m")
		} else {
			interval = parsed
		}
	}

	// 2. Resolve storage key if needed
	storageKey := ""
	if source.Spec.AuthMethod == "storageKey" {
		if source.Spec.StorageKeySecretRef == nil {
			r.setCondition(&source, metav1.ConditionFalse, "SecretNotFound", "storageKeySecretRef is required when authMethod is storageKey")
			if err := r.Status().Update(ctx, &source); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: interval}, nil
		}

		var secret corev1.Secret
		secretKey := types.NamespacedName{
			Name:      source.Spec.StorageKeySecretRef.Name,
			Namespace: source.Namespace,
		}
		if err := r.Get(ctx, secretKey, &secret); err != nil {
			r.setCondition(&source, metav1.ConditionFalse, "SecretNotFound", fmt.Sprintf("secret %q not found: %v", secretKey, err))
			if err := r.Status().Update(ctx, &source); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: interval}, nil
		}
		keyData, ok := secret.Data[source.Spec.StorageKeySecretRef.Key]
		if !ok {
			r.setCondition(&source, metav1.ConditionFalse, "SecretNotFound", fmt.Sprintf("key %q not found in secret %q", source.Spec.StorageKeySecretRef.Key, secretKey.Name))
			if err := r.Status().Update(ctx, &source); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: interval}, nil
		}
		storageKey = string(keyData)
	}

	// 3. Create blob reader
	factory := r.BlobReaderFactory
	if factory == nil {
		factory = azure.NewBlobReader
	}
	blobReader, err := factory(source.Spec.StorageAccountName, source.Spec.AuthMethod, storageKey)
	if err != nil {
		r.setCondition(&source, metav1.ConditionFalse, "BlobAccessError", fmt.Sprintf("creating blob client: %v", err))
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, err
	}

	// 4. Check ETag for changes
	props, err := blobReader.GetProperties(ctx, source.Spec.ContainerName, source.Spec.BlobKey)
	if err != nil {
		r.setCondition(&source, metav1.ConditionFalse, "BlobAccessError", fmt.Sprintf("getting blob properties: %v", err))
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, err
	}

	if props.ETag == source.Status.LastSyncedETag && source.Generation == source.Status.ObservedGeneration {
		logger.V(1).Info("blob unchanged, skipping sync", "etag", props.ETag)
		r.setCondition(&source, metav1.ConditionTrue, "Synced", "ConfigMap is up to date")
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: interval}, nil
	}

	// 5. Download and parse state file
	body, err := blobReader.DownloadBlob(ctx, source.Spec.ContainerName, source.Spec.BlobKey)
	if err != nil {
		r.setCondition(&source, metav1.ConditionFalse, "BlobAccessError", fmt.Sprintf("downloading blob: %v", err))
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, err
	}
	defer body.Close()

	parseResult, err := tfstate.Parse(body)
	if err != nil {
		r.setCondition(&source, metav1.ConditionFalse, "ParseError", fmt.Sprintf("parsing state file: %v", err))
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: interval}, nil
	}

	// 6. Apply output filter and exclude
	filtered := tfstate.ApplyFilter(parseResult.Outputs, source.Spec.OutputFilter)
	filtered = tfstate.ExcludeOutputs(filtered, source.Spec.ExcludeOutputs)

	// 7. Split sensitive outputs if configured
	var configMapData map[string]string
	var secretData map[string][]byte
	if source.Spec.SensitiveOutputsToSecret != nil {
		// Merge autoDetect keys with explicit keys
		sensitiveKeys := make([]string, 0)
		if source.Spec.SensitiveOutputsToSecret.AutoDetect {
			sensitiveKeys = append(sensitiveKeys, parseResult.SensitiveKeys...)
		}
		sensitiveKeys = append(sensitiveKeys, source.Spec.SensitiveOutputsToSecret.Keys...)

		if len(sensitiveKeys) > 0 {
			configMapData, secretData = tfstate.SplitOutputs(filtered, sensitiveKeys)
		} else {
			configMapData = filtered
		}
	} else {
		configMapData = filtered
	}

	// 8. Apply the ConfigMap
	if err := r.applyConfigMap(ctx, &source, configMapData); err != nil {
		r.setCondition(&source, metav1.ConditionFalse, "ConfigMapError", fmt.Sprintf("applying configmap: %v", err))
		if err := r.Status().Update(ctx, &source); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, err
	}

	// 9. Apply the Secret if sensitive outputs are configured
	if secretData != nil {
		if err := r.applySecret(ctx, &source, secretData); err != nil {
			r.setCondition(&source, metav1.ConditionFalse, "SecretError", fmt.Sprintf("applying secret: %v", err))
			if err := r.Status().Update(ctx, &source); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{}, err
		}
	}

	// 10. Update status
	now := metav1.Now()
	source.Status.ObservedGeneration = source.Generation
	source.Status.LastSyncedETag = props.ETag
	source.Status.LastSyncedTime = &now
	source.Status.OutputCount = len(filtered)
	syncMsg := fmt.Sprintf("Successfully synced %d outputs to ConfigMap", len(configMapData))
	if secretData != nil {
		syncMsg = fmt.Sprintf("Successfully synced %d outputs (%d to ConfigMap, %d to Secret)", len(filtered), len(configMapData), len(secretData))
	}
	r.setCondition(&source, metav1.ConditionTrue, "Synced", syncMsg)

	if err := r.Status().Update(ctx, &source); err != nil {
		return ctrl.Result{}, err
	}

	logger.Info("synced terraform state",
		"configmap", fmt.Sprintf("%s/%s", source.Spec.TargetConfigMap.Namespace, source.Spec.TargetConfigMap.Name),
		"configmap_keys", len(configMapData),
		"secret_keys", len(secretData),
		"etag", props.ETag,
	)

	return ctrl.Result{RequeueAfter: interval}, nil
}

func (r *TerraformStateSourceReconciler) applyConfigMap(ctx context.Context, source *tfstatev1alpha1.TerraformStateSource, data map[string]string) error {
	cm := &corev1.ConfigMap{}
	key := types.NamespacedName{
		Name:      source.Spec.TargetConfigMap.Name,
		Namespace: source.Spec.TargetConfigMap.Namespace,
	}

	err := r.Get(ctx, key, cm)
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      source.Spec.TargetConfigMap.Name,
				Namespace: source.Spec.TargetConfigMap.Namespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by":              fieldManager,
					"tfstate.sightmachine.io/source-name":      source.Name,
					"tfstate.sightmachine.io/source-namespace": source.Namespace,
				},
			},
			Data: data,
		}
		return r.Create(ctx, cm)
	}
	if err != nil {
		return err
	}

	// Update existing ConfigMap
	if cm.Labels == nil {
		cm.Labels = make(map[string]string)
	}
	cm.Labels["app.kubernetes.io/managed-by"] = fieldManager
	cm.Labels["tfstate.sightmachine.io/source-name"] = source.Name
	cm.Labels["tfstate.sightmachine.io/source-namespace"] = source.Namespace
	cm.Data = data
	return r.Update(ctx, cm)
}

func (r *TerraformStateSourceReconciler) applySecret(ctx context.Context, source *tfstatev1alpha1.TerraformStateSource, data map[string][]byte) error {
	if source.Spec.SensitiveOutputsToSecret == nil {
		return fmt.Errorf("sensitiveOutputsToSecret is nil, cannot apply secret")
	}
	secret := &corev1.Secret{}
	key := types.NamespacedName{
		Name:      source.Spec.SensitiveOutputsToSecret.Name,
		Namespace: source.Spec.SensitiveOutputsToSecret.Namespace,
	}

	err := r.Get(ctx, key, secret)
	if apierrors.IsNotFound(err) {
		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      source.Spec.SensitiveOutputsToSecret.Name,
				Namespace: source.Spec.SensitiveOutputsToSecret.Namespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by":              fieldManager,
					"tfstate.sightmachine.io/source-name":      source.Name,
					"tfstate.sightmachine.io/source-namespace": source.Namespace,
				},
			},
			Type: corev1.SecretTypeOpaque,
			Data: data,
		}
		return r.Create(ctx, secret)
	}
	if err != nil {
		return err
	}

	if secret.Labels == nil {
		secret.Labels = make(map[string]string)
	}
	secret.Labels["app.kubernetes.io/managed-by"] = fieldManager
	secret.Labels["tfstate.sightmachine.io/source-name"] = source.Name
	secret.Labels["tfstate.sightmachine.io/source-namespace"] = source.Namespace
	secret.Data = data
	return r.Update(ctx, secret)
}

func (r *TerraformStateSourceReconciler) setCondition(source *tfstatev1alpha1.TerraformStateSource, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&source.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             status,
		ObservedGeneration: source.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// SetupWithManager sets up the controller with the Manager.
func (r *TerraformStateSourceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&tfstatev1alpha1.TerraformStateSource{}).
		Named("terraformstatesource").
		Complete(r)
}
