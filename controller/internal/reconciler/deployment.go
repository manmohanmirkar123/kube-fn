package reconciler

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
)

const (
	labelFunctionName = "fn.kube-fn.io/function"
	labelRevisionName = "fn.kube-fn.io/revision"
	labelManagedBy    = "app.kubernetes.io/managed-by"
	managedByValue    = "kube-fn"
	runtimePort       = 8080
)

// DeploymentReconciler manages Deployments for Revisions.
type DeploymentReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func NewDeploymentReconciler(c client.Client, s *runtime.Scheme) *DeploymentReconciler {
	return &DeploymentReconciler{Client: c, Scheme: s}
}

// EnsureDeployment creates or updates the Deployment for a Revision.
func (r *DeploymentReconciler) EnsureDeployment(ctx context.Context, rev *fnv1alpha1.Revision) error {
	desired := r.buildDeployment(rev)
	if err := controllerutil.SetControllerReference(rev, desired, r.Scheme); err != nil {
		return err
	}

	existing := &appsv1.Deployment{}
	err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	// Update mutable fields — do not overwrite Replicas so that KEDA/HPA can manage scale
	existing.Spec.Template.Spec.Containers = desired.Spec.Template.Spec.Containers
	existing.Spec.Template.Spec.InitContainers = desired.Spec.Template.Spec.InitContainers
	existing.Spec.Template.Spec.SecurityContext = desired.Spec.Template.Spec.SecurityContext
	existing.Labels = desired.Labels
	return r.Update(ctx, existing)
}

// ScaleDeployment sets the replica count.
func (r *DeploymentReconciler) ScaleDeployment(ctx context.Context, rev *fnv1alpha1.Revision, replicas int32) error {
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, dep); err != nil {
		return err
	}
	dep.Spec.Replicas = &replicas
	return r.Update(ctx, dep)
}

// DeleteDeployment removes the Deployment.
func (r *DeploymentReconciler) DeleteDeployment(ctx context.Context, rev *fnv1alpha1.Revision) error {
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: rev.Name, Namespace: rev.Namespace}, dep); err != nil {
		return client.IgnoreNotFound(err)
	}
	return r.Delete(ctx, dep)
}

func (r *DeploymentReconciler) buildDeployment(rev *fnv1alpha1.Revision) *appsv1.Deployment {
	spec := rev.Spec.Config
	labels := map[string]string{
		labelFunctionName:          rev.Spec.FunctionRef,
		labelRevisionName:          rev.Name,
		labelManagedBy:             managedByValue,
		"app.kubernetes.io/name":   rev.Spec.FunctionRef,
		"app.kubernetes.io/version": fmt.Sprintf("%d", rev.Spec.RevisionNumber),
	}

	// Resource requirements
	resources := corev1.ResourceRequirements{}
	if spec.Resources.Requests != nil {
		resources.Requests = spec.Resources.Requests
	} else {
		resources.Requests = corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		}
	}
	if spec.Resources.Limits != nil {
		resources.Limits = spec.Resources.Limits
	} else {
		resources.Limits = corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("1000m"),
			corev1.ResourceMemory: resource.MustParse("512Mi"),
		}
	}

	// Liveness & readiness probes
	probe := &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path:   "/healthz",
				Port:   intstr.FromInt(runtimePort),
				Scheme: corev1.URISchemeHTTP,
			},
		},
		InitialDelaySeconds: 5,
		PeriodSeconds:       10,
		TimeoutSeconds:      5,
		FailureThreshold:    3,
		SuccessThreshold:    1,
	}

	allowPrivilegeEscalation := false
	readOnlyRootFS := true
	secCtx := &corev1.SecurityContext{
		AllowPrivilegeEscalation: &allowPrivilegeEscalation,
		ReadOnlyRootFilesystem:   &readOnlyRootFS,
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
	}

	// Handler env var
	envVars := []corev1.EnvVar{
		{Name: "FN_HANDLER", Value: spec.Handler},
		{Name: "FN_RUNTIME", Value: spec.Runtime},
		{Name: "FN_PORT", Value: fmt.Sprintf("%d", runtimePort)},
		{Name: "FN_TIMEOUT", Value: fmt.Sprintf("%d", spec.Timeout)},
		// Downward API
		{Name: "FN_POD_NAME", ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"},
		}},
		{Name: "FN_NAMESPACE", ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"},
		}},
	}
	envVars = append(envVars, spec.Env...)

	// Volumes for writable tmp dirs (read-only root FS needs these)
	volumes := []corev1.Volume{
		{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	}
	volumeMounts := []corev1.VolumeMount{
		{Name: "tmp", MountPath: "/tmp"},
	}

	// Termination grace period
	terminationGracePeriod := int64(30)
	if spec.Timeout > 0 {
		terminationGracePeriod = int64(spec.Timeout) + 5
	}

	// Initial replica count — KEDA/HPA manages ongoing scaling; ensure at least 1 on create
	replicas := int32(spec.Scaling.MinReplicas)
	if replicas == 0 {
		replicas = 1
	}

	// Service account
	saName := spec.ServiceAccountName
	if saName == "" {
		saName = "default"
	}

	// Topology spread — spread across nodes for HA
	maxSkew := int32(1)
	topologySpread := []corev1.TopologySpreadConstraint{
		{
			MaxSkew:           maxSkew,
			TopologyKey:       "kubernetes.io/hostname",
			WhenUnsatisfiable: corev1.ScheduleAnyway,
			LabelSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{labelRevisionName: rev.Name},
			},
		},
	}

	// Image pull policy
	pullPolicy := corev1.PullAlways
	if strings.Contains(rev.Spec.Image, "@sha256:") {
		pullPolicy = corev1.PullIfNotPresent
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rev.Name,
			Namespace: rev.Namespace,
			Labels:    labels,
			Annotations: map[string]string{
				"fn.kube-fn.io/function":        rev.Spec.FunctionRef,
				"fn.kube-fn.io/revision-number": fmt.Sprintf("%d", rev.Spec.RevisionNumber),
			},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{labelRevisionName: rev.Name},
			},
			Strategy: appsv1.DeploymentStrategy{
				Type: appsv1.RollingUpdateDeploymentStrategyType,
				RollingUpdate: &appsv1.RollingUpdateDeployment{
					MaxSurge:       intOrStringPtr(intstr.FromString("25%")),
					MaxUnavailable: intOrStringPtr(intstr.FromInt(0)),
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
						"prometheus.io/port":   "9090",
						"prometheus.io/path":   "/metrics",
					},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName:            saName,
					TerminationGracePeriodSeconds: &terminationGracePeriod,
					SecurityContext: &corev1.PodSecurityContext{},
					TopologySpreadConstraints: topologySpread,
					Volumes:                   volumes,
					Containers: []corev1.Container{
						{
							Name:            "function",
							Image:           rev.Spec.Image,
							ImagePullPolicy: pullPolicy,
							Ports: []corev1.ContainerPort{
								{Name: "http", ContainerPort: runtimePort, Protocol: corev1.ProtocolTCP},
								{Name: "metrics", ContainerPort: 9090, Protocol: corev1.ProtocolTCP},
							},
							Env:             envVars,
							EnvFrom:         spec.EnvFrom,
							Resources:       resources,
							SecurityContext: secCtx,
							VolumeMounts:    volumeMounts,
							LivenessProbe:   probe,
							ReadinessProbe:  probe,
							Lifecycle: &corev1.Lifecycle{
								PreStop: &corev1.LifecycleHandler{
									Exec: &corev1.ExecAction{
										Command: []string{"/bin/sh", "-c", "sleep 5"},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	return dep
}

func intOrStringPtr(v intstr.IntOrString) *intstr.IntOrString { return &v }
