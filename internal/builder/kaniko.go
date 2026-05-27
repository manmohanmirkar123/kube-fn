package builder

import (
	"context"
	"fmt"
	"io"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const kanikoImage = "gcr.io/kaniko-project/executor:v1.21.0"

// KanikoBuilder builds container images using Kaniko inside a Kubernetes Job.
type KanikoBuilder struct {
	client    client.Client
	namespace string
}

// NewKanikoBuilder returns a KanikoBuilder.
func NewKanikoBuilder(c client.Client, namespace string) *KanikoBuilder {
	return &KanikoBuilder{client: c, namespace: namespace}
}

// Build launches a Kaniko Job and waits for completion.
func (b *KanikoBuilder) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	start := time.Now()

	image := fmt.Sprintf("%s/%s:%s", req.RegistryURL, req.ImageName, req.Tag)
	if req.Tag == "" {
		image = fmt.Sprintf("%s/%s:%s", req.RegistryURL, req.ImageName, req.ID[:8])
	}

	// Build args as --build-arg KEY=VALUE
	var buildArgs []string
	for k, v := range req.BuildArgs {
		buildArgs = append(buildArgs, fmt.Sprintf("--build-arg=%s=%s", k, v))
	}
	if req.NoCache {
		buildArgs = append(buildArgs, "--no-cache")
	}
	if req.CacheFrom != "" {
		buildArgs = append(buildArgs, "--cache-repo="+req.CacheFrom)
	}
	buildArgs = append(buildArgs, "--destination="+image)
	buildArgs = append(buildArgs, "--context=dir:///workspace")
	buildArgs = append(buildArgs, "--cache=true")

	kanikoImg := req.BuilderImage
	if kanikoImg == "" {
		kanikoImg = kanikoImage
	}

	ttl := int32(600)
	backoff := int32(0)
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "fn-build-" + req.ID,
			Namespace: b.namespace,
			Labels: map[string]string{
				"fn.kube-fn.io/build-id":  req.ID,
				"fn.kube-fn.io/function":  req.Name,
				"app.kubernetes.io/managed-by": "kube-fn",
			},
			Annotations: map[string]string{
				"fn.kube-fn.io/image": image,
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
					RestartPolicy:      corev1.RestartPolicyNever,
					ServiceAccountName: "fn-builder",
					InitContainers: []corev1.Container{
						{
							Name:  "source-downloader",
							Image: "busybox:1.36",
							Command: []string{"sh", "-c",
								"echo 'Source download placeholder — real impl downloads from object store'"},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name:  "kaniko",
							Image: kanikoImg,
							Args:  buildArgs,
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
								{Name: "docker-config", MountPath: "/kaniko/.docker"},
							},
							Env: []corev1.EnvVar{
								{Name: "DOCKER_CONFIG", Value: "/kaniko/.docker"},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "workspace",
							VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
						},
						{
							Name: "docker-config",
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{SecretName: "fn-registry-credentials"},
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

	// Poll until job completes
	if err := b.waitForJob(ctx, job.Name, 20*time.Minute); err != nil {
		return nil, err
	}

	return &BuildResult{
		ImageURI: image,
		Duration: time.Since(start),
	}, nil
}

func (b *KanikoBuilder) waitForJob(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job := &batchv1.Job{}
		if err := b.client.Get(ctx, types.NamespacedName{Name: name, Namespace: b.namespace}, job); err != nil {
			if apierrors.IsNotFound(err) {
				return fmt.Errorf("job disappeared")
			}
			return err
		}
		if job.Status.Succeeded > 0 {
			return nil
		}
		if job.Status.Failed > 0 {
			return fmt.Errorf("build job failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return fmt.Errorf("build timed out after %s", timeout)
}

// StreamLogs returns a log stream for a build job pod.
func (b *KanikoBuilder) StreamLogs(ctx context.Context, buildID string) (io.ReadCloser, error) {
	return nil, fmt.Errorf("log streaming requires core/v1 client — not implemented in this stub")
}

// Cancel deletes the build job.
func (b *KanikoBuilder) Cancel(ctx context.Context, buildID string) error {
	job := &batchv1.Job{}
	name := "fn-build-" + buildID
	if err := b.client.Get(ctx, types.NamespacedName{Name: name, Namespace: b.namespace}, job); err != nil {
		return client.IgnoreNotFound(err)
	}
	propagation := metav1.DeletePropagationForeground
	return b.client.Delete(ctx, job, &client.DeleteOptions{
		PropagationPolicy: &propagation,
	})
}
