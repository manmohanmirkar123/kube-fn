package builder

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	defaultBuilderImage = "paketobuildpacks/builder-jammy-base:latest"
	lifecycleImage      = "buildpacksio/lifecycle:0.17.0"
)

// BuildpacksBuilder builds images using Cloud Native Buildpacks.
type BuildpacksBuilder struct {
	client       client.Client
	namespace    string
	builderImage string
}

// NewBuildpacksBuilder returns a BuildpacksBuilder.
func NewBuildpacksBuilder(c client.Client, namespace, builderImage string) *BuildpacksBuilder {
	if builderImage == "" {
		builderImage = defaultBuilderImage
	}
	return &BuildpacksBuilder{
		client:       c,
		namespace:    namespace,
		builderImage: builderImage,
	}
}

// Build launches a pack-based build Job.
func (b *BuildpacksBuilder) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	start := time.Now()

	image := fmt.Sprintf("%s/%s:%s", req.RegistryURL, req.ImageName, req.Tag)
	if req.Tag == "" {
		image = fmt.Sprintf("%s/%s:build-%s", req.RegistryURL, req.ImageName, req.ID[:8])
	}

	builderImage := req.BuilderImage
	if builderImage == "" {
		builderImage = b.builderImage
	}

	// Env args for the lifecycle
	envArgs := []string{
		"--env", fmt.Sprintf("FN_HANDLER=%s", req.Handler),
		"--env", fmt.Sprintf("FN_RUNTIME=%s", req.Runtime),
	}
	for k, v := range req.BuildArgs {
		envArgs = append(envArgs, "--env", fmt.Sprintf("%s=%s", k, v))
	}

	args := append([]string{
		"build", image,
		"--builder", builderImage,
		"--path", "/workspace",
		"--pull-policy", "if-not-present",
	}, envArgs...)

	if req.NoCache {
		args = append(args, "--no-pull")
	}
	if req.CacheFrom != "" {
		args = append(args, "--cache-image", req.CacheFrom)
	}

	ttl := int32(600)
	backoff := int32(1)

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "fn-build-" + req.ID,
			Namespace: b.namespace,
			Labels: map[string]string{
				"fn.kube-fn.io/build-id":       req.ID,
				"fn.kube-fn.io/function":        req.Name,
				"fn.kube-fn.io/builder":         "buildpacks",
				"app.kubernetes.io/managed-by":  "kube-fn",
			},
		},
		Spec: batchv1.JobSpec{
			TTLSecondsAfterFinished: &ttl,
			BackoffLimit:            &backoff,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"fn.kube-fn.io/build-id": req.ID},
				},
				Spec: corev1.PodSpec{
					RestartPolicy:      corev1.RestartPolicyOnFailure,
					ServiceAccountName: "fn-builder",
					Volumes: []corev1.Volume{
						{Name: "workspace", VolumeSource: corev1.VolumeSource{
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						}},
						{Name: "docker-config", VolumeSource: corev1.VolumeSource{
							Secret: &corev1.SecretVolumeSource{SecretName: "fn-registry-credentials"},
						}},
						{Name: "layers", VolumeSource: corev1.VolumeSource{
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						}},
					},
					InitContainers: []corev1.Container{
						{
							Name:    "source-prep",
							Image:   "busybox:1.36",
							Command: []string{"sh", "-c", "echo 'Source ready'"},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name:    "pack",
							Image:   "buildpacksio/pack:v0.33.2",
							Args:    args,
							Env: []corev1.EnvVar{
								{Name: "DOCKER_CONFIG", Value: "/root/.docker"},
								{Name: "CNB_PLATFORM_API", Value: "0.12"},
							},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
								{Name: "docker-config", MountPath: "/root/.docker"},
								{Name: "layers", MountPath: "/layers"},
							},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    parseResource("500m"),
									corev1.ResourceMemory: parseResource("1Gi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    parseResource("2000m"),
									corev1.ResourceMemory: parseResource("4Gi"),
								},
							},
						},
					},
				},
			},
		},
	}

	if err := b.client.Create(ctx, job); err != nil {
		return nil, fmt.Errorf("creating build job: %w", err)
	}

	if err := b.waitForJob(ctx, job.Name, 30*time.Minute); err != nil {
		return nil, err
	}

	return &BuildResult{
		ImageURI: image,
		Duration: time.Since(start),
	}, nil
}

func (b *BuildpacksBuilder) waitForJob(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job := &batchv1.Job{}
		if err := b.client.Get(ctx, types.NamespacedName{Name: name, Namespace: b.namespace}, job); err != nil {
			if apierrors.IsNotFound(err) {
				return fmt.Errorf("build job not found")
			}
			return err
		}
		for _, c := range job.Status.Conditions {
			if c.Type == batchv1.JobComplete && c.Status == corev1.ConditionTrue {
				return nil
			}
			if c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue {
				return fmt.Errorf("build job failed: %s", c.Message)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return fmt.Errorf("build timed out after %s", timeout)
}

// StreamLogs is a stub — real implementation uses k8s log streaming.
func (b *BuildpacksBuilder) StreamLogs(ctx context.Context, buildID string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("Log streaming requires k8s client with pod log support\n")), nil
}

// Cancel deletes the build job.
func (b *BuildpacksBuilder) Cancel(ctx context.Context, buildID string) error {
	job := &batchv1.Job{}
	name := "fn-build-" + buildID
	if err := b.client.Get(ctx, types.NamespacedName{Name: name, Namespace: b.namespace}, job); err != nil {
		return client.IgnoreNotFound(err)
	}
	propagation := metav1.DeletePropagationForeground
	return b.client.Delete(ctx, job, &client.DeleteOptions{PropagationPolicy: &propagation})
}

func parseResource(s string) resource.Quantity {
	return resource.MustParse(s)
}
