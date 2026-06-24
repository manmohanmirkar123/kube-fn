package reconciler

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

var httpScaledObjectGVK = schema.GroupVersionKind{
	Group:   "http.keda.sh",
	Version: "v1alpha1",
	Kind:    "HTTPScaledObject",
}

// HTTPSOReconciler manages KEDA HTTPScaledObjects for Revisions.
type HTTPSOReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func NewHTTPSOReconciler(c client.Client, s *runtime.Scheme) *HTTPSOReconciler {
	return &HTTPSOReconciler{Client: c, Scheme: s}
}

// EnsureHTTPScaledObject creates or updates a KEDA HTTPScaledObject for the Revision.
// The virtual host (<fnName>.<namespace>) is used by the KEDA interceptor to match
// incoming requests from the gateway to this function's Deployment.
func (r *HTTPSOReconciler) EnsureHTTPScaledObject(ctx context.Context, rev *fnv1alpha1.Revision) error {
	spec := rev.Spec.Config.Scaling

	minReplicas := int64(spec.MinReplicas) // 0 is valid: enables scale-to-zero
	maxReplicas := int64(spec.MaxReplicas)
	if maxReplicas == 0 {
		maxReplicas = 10
	}
	cooldown := int64(spec.CooldownSeconds)
	if cooldown == 0 {
		cooldown = 60
	}
	// targetRPS is the target requests-per-second per replica for scale-out.
	// Lower = more replicas under load. Default 200 req/s per replica.
	targetRPS := int64(200)
	if spec.TargetConcurrency != nil && *spec.TargetConcurrency > 0 {
		targetRPS = int64(*spec.TargetConcurrency)
	}

	fnName := rev.Spec.FunctionRef
	// virtualHost is set as the Host header by the gateway when routing through
	// the KEDA HTTP interceptor. Must match HTTPScaledObject.spec.hosts.
	virtualHost := fnName + "." + rev.Namespace

	desired := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "http.keda.sh/v1alpha1",
			"kind":       "HTTPScaledObject",
			"metadata": map[string]interface{}{
				"name":      rev.Name,
				"namespace": rev.Namespace,
				"labels": map[string]interface{}{
					labelFunctionName: fnName,
					labelRevisionName: rev.Name,
					labelManagedBy:    managedByValue,
				},
				"ownerReferences": []interface{}{
					map[string]interface{}{
						"apiVersion":         "fn.kube-fn.io/v1alpha1",
						"kind":               "Revision",
						"name":               rev.Name,
						"uid":                string(rev.UID),
						"controller":         true,
						"blockOwnerDeletion": true,
					},
				},
			},
			"spec": map[string]interface{}{
				"hosts": []interface{}{virtualHost},
				"scaleTargetRef": map[string]interface{}{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"name":       rev.Name,
					// function-level Service (named after the function, not the revision)
					// that the interceptor forwards to once pods are ready.
					"service": fnName,
					"port":    int64(80),
				},
				"replicas": map[string]interface{}{
					"min": minReplicas,
					"max": maxReplicas,
				},
				"scalingMetric": map[string]interface{}{
					"requestRate": map[string]interface{}{
						"targetValue": targetRPS,
						"window":      "30s",
						"granularity": "1s",
					},
				},
				"scaledownPeriod": cooldown,
			},
		},
	}
	desired.SetGroupVersionKind(httpScaledObjectGVK)

	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(httpScaledObjectGVK)
	err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	existing.Object["spec"] = desired.Object["spec"]
	existing.SetLabels(desired.GetLabels())
	return r.Update(ctx, existing)
}

// DeleteHTTPScaledObject removes the HTTPScaledObject for a Revision.
func (r *HTTPSOReconciler) DeleteHTTPScaledObject(ctx context.Context, rev *fnv1alpha1.Revision) error {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(httpScaledObjectGVK)
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	return client.IgnoreNotFound(r.Delete(ctx, obj))
}
