package reconciler

import (
	"context"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

// HPAReconciler manages HorizontalPodAutoscalers for Revisions.
type HPAReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func NewHPAReconciler(c client.Client, s *runtime.Scheme) *HPAReconciler {
	return &HPAReconciler{Client: c, Scheme: s}
}

// EnsureHPA creates or updates a native HPA for a Revision.
func (r *HPAReconciler) EnsureHPA(ctx context.Context, rev *fnv1alpha1.Revision) error {
	spec := rev.Spec.Config.Scaling

	minReplicas := spec.MinReplicas
	if minReplicas == 0 && !spec.ScaleToZero {
		minReplicas = 1
	}
	// Native HPA does not support minReplicas=0; for scale-to-zero use KEDA
	if minReplicas == 0 {
		minReplicas = 1
	}

	cpuTarget := spec.TargetCPUUtilization
	if cpuTarget == 0 {
		cpuTarget = 70
	}

	metrics := []autoscalingv2.MetricSpec{
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceCPU,
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.UtilizationMetricType,
					AverageUtilization: &cpuTarget,
				},
			},
		},
		{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: corev1.ResourceMemory,
				Target: autoscalingv2.MetricTarget{
					Type:         autoscalingv2.AverageValueMetricType,
					AverageValue: resourcePtr(resource.MustParse("400Mi")),
				},
			},
		},
	}

	maxReplicas := spec.MaxReplicas
	if maxReplicas == 0 {
		maxReplicas = 10
	}

	desired := &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rev.Name,
			Namespace: rev.Namespace,
			Labels: map[string]string{
				labelFunctionName: rev.Spec.FunctionRef,
				labelRevisionName: rev.Name,
				labelManagedBy:    managedByValue,
			},
		},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       rev.Name,
			},
			MinReplicas: &minReplicas,
			MaxReplicas: maxReplicas,
			Metrics:     metrics,
		},
	}

	if err := controllerutil.SetControllerReference(rev, desired, r.Scheme); err != nil {
		return err
	}

	existing := &autoscalingv2.HorizontalPodAutoscaler{}
	err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	existing.Spec = desired.Spec
	return r.Update(ctx, existing)
}

// DeleteHPA removes the HPA for a Revision.
func (r *HPAReconciler) DeleteHPA(ctx context.Context, rev *fnv1alpha1.Revision) error {
	hpa := &autoscalingv2.HorizontalPodAutoscaler{}
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, hpa); err != nil {
		return client.IgnoreNotFound(err)
	}
	return r.Delete(ctx, hpa)
}

func resourcePtr(q resource.Quantity) *resource.Quantity { return &q }
