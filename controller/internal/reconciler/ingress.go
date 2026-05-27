package reconciler

import (
	"context"
	"fmt"

	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

// IngressReconciler manages Ingress resources for Functions.
type IngressReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	ClusterDomain string
	IngressClass  string
	ClusterIssuer string
}

func NewIngressReconciler(c client.Client, s *runtime.Scheme, clusterDomain, ingressClass, clusterIssuer string) *IngressReconciler {
	if clusterDomain == "" {
		clusterDomain = "cluster.local"
	}
	if ingressClass == "" {
		ingressClass = "nginx"
	}
	if clusterIssuer == "" {
		clusterIssuer = "letsencrypt-prod"
	}
	return &IngressReconciler{
		Client:        c,
		Scheme:        s,
		ClusterDomain: clusterDomain,
		IngressClass:  ingressClass,
		ClusterIssuer: clusterIssuer,
	}
}

// EnsureIngress creates or updates the Ingress for a Function.
func (r *IngressReconciler) EnsureIngress(ctx context.Context, fn *fnv1alpha1.Function) error {
	host := fmt.Sprintf("%s.%s.fn.%s", fn.Name, fn.Namespace, r.ClusterDomain)
	pathType := networkingv1.PathTypePrefix

	desired := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fn.Name,
			Namespace: fn.Namespace,
			Labels: map[string]string{
				labelFunctionName: fn.Name,
				labelManagedBy:    managedByValue,
			},
			Annotations: map[string]string{
				"cert-manager.io/cluster-issuer":                  r.ClusterIssuer,
				"nginx.ingress.kubernetes.io/proxy-read-timeout":  "300",
				"nginx.ingress.kubernetes.io/proxy-send-timeout":  "300",
				"nginx.ingress.kubernetes.io/proxy-body-size":     "50m",
				"nginx.ingress.kubernetes.io/enable-cors":         "true",
				"nginx.ingress.kubernetes.io/cors-allow-origin":   "*",
				"nginx.ingress.kubernetes.io/cors-allow-methods":  "GET, POST, PUT, DELETE, PATCH, OPTIONS",
				"nginx.ingress.kubernetes.io/cors-allow-headers":  "DNT,Keep-Alive,User-Agent,X-Requested-With,If-Modified-Since,Cache-Control,Content-Type,Range,Authorization",
			},
		},
		Spec: networkingv1.IngressSpec{
			IngressClassName: &r.IngressClass,
			TLS: []networkingv1.IngressTLS{
				{
					Hosts:      []string{host},
					SecretName: fn.Name + "-tls",
				},
			},
			Rules: []networkingv1.IngressRule{
				{
					Host: host,
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{
									Path:     "/",
									PathType: &pathType,
									Backend: networkingv1.IngressBackend{
										Service: &networkingv1.IngressServiceBackend{
											Name: fn.Name,
											Port: networkingv1.ServiceBackendPort{Number: 80},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	if err := controllerutil.SetControllerReference(fn, desired, r.Scheme); err != nil {
		return err
	}

	existing := &networkingv1.Ingress{}
	err := r.Get(ctx, types.NamespacedName{Name: fn.Name, Namespace: fn.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	existing.Spec = desired.Spec
	existing.Annotations = desired.Annotations
	existing.Labels = desired.Labels
	return r.Update(ctx, existing)
}

// DeleteIngress removes the Ingress for a Function.
func (r *IngressReconciler) DeleteIngress(ctx context.Context, fnName, namespace string) error {
	ing := &networkingv1.Ingress{}
	if err := r.Get(ctx, types.NamespacedName{Name: fnName, Namespace: namespace}, ing); err != nil {
		return client.IgnoreNotFound(err)
	}
	return r.Delete(ctx, ing)
}

// FunctionURL returns the HTTPS URL for a Function.
func (r *IngressReconciler) FunctionURL(fn *fnv1alpha1.Function) string {
	return fmt.Sprintf("https://%s.%s.fn.%s", fn.Name, fn.Namespace, r.ClusterDomain)
}
