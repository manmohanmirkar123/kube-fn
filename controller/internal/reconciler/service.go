package reconciler

import (
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"context"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

// ServiceReconciler manages Services for Revisions.
type ServiceReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func NewServiceReconciler(c client.Client, s *runtime.Scheme) *ServiceReconciler {
	return &ServiceReconciler{Client: c, Scheme: s}
}

// EnsureService creates or updates the ClusterIP Service for a Revision.
func (r *ServiceReconciler) EnsureService(ctx context.Context, rev *fnv1alpha1.Revision) error {
	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rev.Name,
			Namespace: rev.Namespace,
			Labels: map[string]string{
				labelFunctionName: rev.Spec.FunctionRef,
				labelRevisionName: rev.Name,
				labelManagedBy:    managedByValue,
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP,
			Selector: map[string]string{
				labelRevisionName: rev.Name,
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       80,
					TargetPort: intstr.FromInt(runtimePort),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "metrics",
					Port:       9090,
					TargetPort: intstr.FromInt(9090),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}

	if err := controllerutil.SetControllerReference(rev, desired, r.Scheme); err != nil {
		return err
	}

	existing := &corev1.Service{}
	err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	// Preserve ClusterIP — it's immutable
	desired.Spec.ClusterIP = existing.Spec.ClusterIP
	existing.Spec = desired.Spec
	existing.Labels = desired.Labels
	return r.Update(ctx, existing)
}

// EnsureFunctionService creates or updates the top-level Service for a Function
// that routes to the current active revision (used by Ingress).
func (r *ServiceReconciler) EnsureFunctionService(ctx context.Context, fnName, namespace, currentRevision string, scheme *runtime.Scheme) error {
	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fnName,
			Namespace: namespace,
			Labels: map[string]string{
				labelFunctionName: fnName,
				labelManagedBy:    managedByValue,
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP,
			Selector: map[string]string{
				labelRevisionName: currentRevision,
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       80,
					TargetPort: intstr.FromInt(runtimePort),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}

	existing := &corev1.Service{}
	err := r.Get(ctx, types.NamespacedName{Name: fnName, Namespace: namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	// Update the selector to point to the new revision
	existing.Spec.Selector = desired.Spec.Selector
	existing.Labels = desired.Labels
	return r.Update(ctx, existing)
}
