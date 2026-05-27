package k8s

import (
	"context"
	"fmt"
	"io"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	fnv1alpha1 "github.com/manmohanmirkar123/kube-fn/pkg/apis/fn/v1alpha1"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	k8scoreclient "k8s.io/client-go/kubernetes"
)

// LogOptions configures pod log streaming.
type LogOptions struct {
	TailLines  int64
	Follow     bool
	Since      time.Duration
	Timestamps bool
	Revision   string
	Pod        string
}

// CreateFunctionRequest is the API payload for creating/updating a Function.
type CreateFunctionRequest struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	Runtime     string            `json:"runtime"`
	Handler     string            `json:"handler"`
	Image       string            `json:"image,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	MinReplicas int32             `json:"minReplicas"`
	MaxReplicas int32             `json:"maxReplicas"`
	ScaleToZero bool              `json:"scaleToZero"`
	Timeout     int32             `json:"timeout"`
	MemoryMi    int32             `json:"memoryMi"`
	CPUm        int32             `json:"cpuMillicores"`
}

// Client wraps the Kubernetes API client for the gateway.
type Client struct {
	scheme    *runtime.Scheme
	rc        client.Client
	coreClient k8scoreclient.Interface
	watchNS   string
}

// New creates a Client using in-cluster config or kubeconfig file.
func New(kubeconfig, watchNamespace string) (*Client, error) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = fnv1alpha1.AddToScheme(scheme)

	var restCfg *rest.Config
	var err error
	if kubeconfig != "" {
		restCfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	} else {
		restCfg, err = rest.InClusterConfig()
		if err != nil {
			restCfg, err = clientcmd.BuildConfigFromFlags("", clientcmd.RecommendedHomeFile)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("building kubeconfig: %w", err)
	}

	rc, err := client.New(restCfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, err
	}

	coreClient, err := k8scoreclient.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}

	return &Client{
		scheme:     scheme,
		rc:         rc,
		coreClient: coreClient,
		watchNS:    watchNamespace,
	}, nil
}

// Start starts background informers (no-op in this implementation — using direct API calls).
func (c *Client) Start(ctx context.Context) {}

// ─── Function operations ──────────────────────────────────────────────────────

func (c *Client) ListFunctions(ctx context.Context, namespace string) ([]FunctionSummary, error) {
	list := &fnv1alpha1.FunctionList{}
	if err := c.rc.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	summaries := make([]FunctionSummary, len(list.Items))
	for i, fn := range list.Items {
		summaries[i] = toSummary(&fn)
	}
	return summaries, nil
}

func (c *Client) GetFunction(ctx context.Context, name, namespace string) (*FunctionDetail, error) {
	fn := &fnv1alpha1.Function{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, fn); err != nil {
		return nil, err
	}
	return toDetail(fn), nil
}

func (c *Client) CreateFunction(ctx context.Context, req CreateFunctionRequest) (*FunctionSummary, error) {
	fn := requestToFunction(req)
	if err := c.rc.Create(ctx, fn); err != nil {
		return nil, err
	}
	s := toSummary(fn)
	return &s, nil
}

func (c *Client) UpdateFunction(ctx context.Context, name, namespace string, req CreateFunctionRequest) (*FunctionSummary, error) {
	fn := &fnv1alpha1.Function{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, fn); err != nil {
		if apierrors.IsNotFound(err) {
			return c.CreateFunction(ctx, req)
		}
		return nil, err
	}
	applyRequest(fn, req)
	if err := c.rc.Update(ctx, fn); err != nil {
		return nil, err
	}
	s := toSummary(fn)
	return &s, nil
}

func (c *Client) DeleteFunction(ctx context.Context, name, namespace string) error {
	fn := &fnv1alpha1.Function{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, fn); err != nil {
		return client.IgnoreNotFound(err)
	}
	return c.rc.Delete(ctx, fn)
}

func (c *Client) ListRevisions(ctx context.Context, fnName, namespace string) ([]RevisionSummary, error) {
	list := &fnv1alpha1.RevisionList{}
	if err := c.rc.List(ctx, list, client.InNamespace(namespace),
		client.MatchingLabels{"fn.kube-fn.io/function": fnName}); err != nil {
		return nil, err
	}
	result := make([]RevisionSummary, len(list.Items))
	for i, rev := range list.Items {
		result[i] = RevisionSummary{
			Name:           rev.Name,
			RevisionNumber: rev.Spec.RevisionNumber,
			Image:          rev.Spec.Image,
			TrafficWeight:  rev.Spec.TrafficWeight,
			Phase:          rev.Status.Phase,
			ReadyReplicas:  rev.Status.ReadyReplicas,
			CreatedAt:      rev.CreationTimestamp.Time,
		}
	}
	return result, nil
}

func (c *Client) ScaleFunction(ctx context.Context, name, namespace string, min, max int32) error {
	fn := &fnv1alpha1.Function{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, fn); err != nil {
		return err
	}
	fn.Spec.Scaling.MinReplicas = min
	fn.Spec.Scaling.MaxReplicas = max
	fn.Spec.Scaling.ScaleToZero = min == 0
	return c.rc.Update(ctx, fn)
}

func (c *Client) RollbackFunction(ctx context.Context, name, namespace, revisionName string) (*FunctionSummary, error) {
	fn := &fnv1alpha1.Function{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, fn); err != nil {
		return nil, err
	}

	target := revisionName
	if target == "" {
		target = fn.Status.PreviousRevision
	}
	if target == "" {
		return nil, fmt.Errorf("no previous revision to roll back to")
	}

	// Fetch target revision to copy its config
	rev := &fnv1alpha1.Revision{}
	if err := c.rc.Get(ctx, types.NamespacedName{Name: target, Namespace: namespace}, rev); err != nil {
		return nil, fmt.Errorf("revision %q not found: %w", target, err)
	}

	// Apply the target revision's config to the Function spec
	fn.Spec = rev.Spec.Config
	fn.Spec.Image = rev.Spec.Image
	fn.Status.CurrentRevision = target

	if err := c.rc.Update(ctx, fn); err != nil {
		return nil, err
	}
	s := toSummary(fn)
	return &s, nil
}

// ─── Logs ─────────────────────────────────────────────────────────────────────

func (c *Client) StreamPodLogs(ctx context.Context, fnName, namespace string, opts LogOptions) (io.ReadCloser, error) {
	// Find pods for the function
	pods, err := c.coreClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("fn.kube-fn.io/function=%s", fnName),
	})
	if err != nil {
		return nil, err
	}
	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no pods found for function %q", fnName)
	}

	pod := pods.Items[0]
	tailLines := opts.TailLines
	logOpts := &corev1.PodLogOptions{
		Follow:     opts.Follow,
		Timestamps: opts.Timestamps,
	}
	if tailLines > 0 {
		logOpts.TailLines = &tailLines
	}
	if opts.Since > 0 {
		since := metav1.NewTime(time.Now().Add(-opts.Since))
		logOpts.SinceTime = &since
	}

	return c.coreClient.CoreV1().Pods(namespace).GetLogs(pod.Name, logOpts).Stream(ctx)
}

// ─── Builds ───────────────────────────────────────────────────────────────────

// StoreBuildSource stores the source tarball and a generated Dockerfile in a ConfigMap.
func (c *Client) StoreBuildSource(ctx context.Context, buildID, namespace, dockerfile string, tarball []byte) error {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "fn-src-" + buildID,
			Namespace: namespace,
			Labels:    map[string]string{"fn.kube-fn.io/build-id": buildID},
		},
		Data:       map[string]string{"Dockerfile": dockerfile},
		BinaryData: map[string][]byte{"archive.tar.gz": tarball},
	}
	_, err := c.coreClient.CoreV1().ConfigMaps(namespace).Create(ctx, cm, metav1.CreateOptions{})
	return err
}

// CreateKanikoJob launches a Kaniko Job that extracts source from a ConfigMap and builds the image.
// registryHost is the push-side host (e.g. "kind-registry:5000") used as the layer cache repo.
func (c *Client) CreateKanikoJob(ctx context.Context, buildID, namespace, functionName, image, registryHost string, insecure bool) error {
	kanikoImage := "gcr.io/kaniko-project/executor:v1.21.0"
	ttl := int32(600)
	backoff := int32(0)

	cacheRepo := registryHost + "/kaniko-cache"
	kanikoArgs := []string{
		"--context=dir:///workspace",
		"--destination=" + image,
		"--cache=true",
		"--cache-repo=" + cacheRepo,
		"--compressed-caching=false",
		"--snapshot-mode=redo",
	}
	if insecure {
		kanikoArgs = append(kanikoArgs, "--insecure", "--skip-tls-verify", "--insecure-pull")
	}

	initCmd := "tar -xzf /fn-src/archive.tar.gz -C /workspace 2>/dev/null || true && " +
		"cp /fn-src/Dockerfile /workspace/Dockerfile && " +
		"touch /workspace/requirements.txt"

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "fn-build-" + buildID,
			Namespace: namespace,
			Labels: map[string]string{
				"fn.kube-fn.io/build-id": buildID,
				"fn.kube-fn.io/function": functionName,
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
					Labels: map[string]string{"fn.kube-fn.io/build-id": buildID},
				},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyNever,
					InitContainers: []corev1.Container{
						{
							Name:    "source-prep",
							Image:   "busybox:1.36",
							Command: []string{"sh", "-c", initCmd},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
								{Name: "fn-src", MountPath: "/fn-src"},
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name:  "kaniko",
							Image: kanikoImage,
							Args:  kanikoArgs,
							VolumeMounts: []corev1.VolumeMount{
								{Name: "workspace", MountPath: "/workspace"},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "workspace",
							VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
						},
						{
							Name: "fn-src",
							VolumeSource: corev1.VolumeSource{
								ConfigMap: &corev1.ConfigMapVolumeSource{
									LocalObjectReference: corev1.LocalObjectReference{Name: "fn-src-" + buildID},
								},
							},
						},
					},
				},
			},
		},
	}

	_, err := c.coreClient.BatchV1().Jobs(namespace).Create(ctx, job, metav1.CreateOptions{})
	return err
}

// GetJobStatus returns the phase, image URI, and message for a build Job.
func (c *Client) GetJobStatus(ctx context.Context, buildID, namespace string) (phase, imageURI, message string, err error) {
	job, err := c.coreClient.BatchV1().Jobs(namespace).Get(ctx, "fn-build-"+buildID, metav1.GetOptions{})
	if err != nil {
		return "", "", "", err
	}
	imageURI = job.Annotations["fn.kube-fn.io/image"]
	if job.Status.Succeeded > 0 {
		return "Pushed", imageURI, "", nil
	}
	if job.Status.Failed > 0 {
		return "Failed", "", "build job failed", nil
	}
	if job.Status.Active > 0 {
		return "Building", "", "", nil
	}
	return "Pending", "", "", nil
}

// StreamBuildJobLogs finds the pod for the given build and streams its logs.
func (c *Client) StreamBuildJobLogs(ctx context.Context, buildID, namespace string) (io.ReadCloser, error) {
	pods, err := c.coreClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "fn.kube-fn.io/build-id=" + buildID,
	})
	if err != nil {
		return nil, err
	}
	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no pod found for build %q", buildID)
	}
	pod := pods.Items[0]
	return c.coreClient.CoreV1().Pods(namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
		Follow: true,
	}).Stream(ctx)
}

// DeleteBuildSource removes the source ConfigMap for a build.
func (c *Client) DeleteBuildSource(ctx context.Context, buildID, namespace string) error {
	return c.coreClient.CoreV1().ConfigMaps(namespace).Delete(ctx, "fn-src-"+buildID, metav1.DeleteOptions{})
}

// ─── Events ───────────────────────────────────────────────────────────────────

func (c *Client) ListPodEvents(ctx context.Context, fnName, namespace string) ([]EventSummary, error) {
	events, err := c.coreClient.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: fmt.Sprintf("involvedObject.name=%s", fnName),
	})
	if err != nil {
		return nil, err
	}

	result := make([]EventSummary, len(events.Items))
	for i, ev := range events.Items {
		result[i] = EventSummary{
			Type:    ev.Type,
			Reason:  ev.Reason,
			Message: ev.Message,
			Time:    ev.LastTimestamp.Time,
			Count:   ev.Count,
		}
	}
	return result, nil
}

// ─── Domain types ─────────────────────────────────────────────────────────────

type FunctionSummary struct {
	Name            string    `json:"name"`
	Namespace       string    `json:"namespace"`
	Runtime         string    `json:"runtime"`
	Status          string    `json:"status"`
	ReadyReplicas   int32     `json:"readyReplicas"`
	URL             string    `json:"url"`
	CurrentRevision string    `json:"currentRevision"`
	CreatedAt       time.Time `json:"createdAt"`
}

type FunctionDetail struct {
	FunctionSummary
	Handler         string         `json:"handler"`
	Image           string         `json:"image"`
	MinReplicas     int32          `json:"minReplicas"`
	MaxReplicas     int32          `json:"maxReplicas"`
	ScaleToZero     bool           `json:"scaleToZero"`
	Timeout         int32          `json:"timeout"`
	Traffic         []TrafficEntry `json:"traffic"`
	PreviousRevision string        `json:"previousRevision"`
}

type TrafficEntry struct {
	RevisionName string `json:"revisionName"`
	Weight       int32  `json:"weight"`
}

type RevisionSummary struct {
	Name           string    `json:"name"`
	RevisionNumber int64     `json:"revisionNumber"`
	Image          string    `json:"image"`
	TrafficWeight  int32     `json:"trafficWeight"`
	Phase          string    `json:"phase"`
	ReadyReplicas  int32     `json:"readyReplicas"`
	CreatedAt      time.Time `json:"createdAt"`
}

type EventSummary struct {
	Type    string    `json:"type"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
	Count   int32     `json:"count"`
}

// ─── Conversion helpers ───────────────────────────────────────────────────────

func toSummary(fn *fnv1alpha1.Function) FunctionSummary {
	status := "Unknown"
	for _, c := range fn.Status.Conditions {
		if c.Type == fnv1alpha1.FunctionReady {
			if c.Status == metav1.ConditionTrue {
				status = "Ready"
			} else {
				status = c.Reason
			}
		}
	}
	return FunctionSummary{
		Name:            fn.Name,
		Namespace:       fn.Namespace,
		Runtime:         fn.Spec.Runtime,
		Status:          status,
		ReadyReplicas:   fn.Status.ReadyReplicas,
		URL:             fn.Status.URL,
		CurrentRevision: fn.Status.CurrentRevision,
		CreatedAt:       fn.CreationTimestamp.Time,
	}
}

func toDetail(fn *fnv1alpha1.Function) *FunctionDetail {
	s := toSummary(fn)
	traffic := make([]TrafficEntry, len(fn.Spec.Traffic))
	for i, t := range fn.Spec.Traffic {
		traffic[i] = TrafficEntry{RevisionName: t.RevisionName, Weight: t.Weight}
	}
	return &FunctionDetail{
		FunctionSummary:  s,
		Handler:          fn.Spec.Handler,
		Image:            fn.Spec.Image,
		MinReplicas:      fn.Spec.Scaling.MinReplicas,
		MaxReplicas:      fn.Spec.Scaling.MaxReplicas,
		ScaleToZero:      fn.Spec.Scaling.ScaleToZero,
		Timeout:          fn.Spec.Timeout,
		Traffic:          traffic,
		PreviousRevision: fn.Status.PreviousRevision,
	}
}

func requestToFunction(req CreateFunctionRequest) *fnv1alpha1.Function {
	fn := &fnv1alpha1.Function{
		ObjectMeta: metav1.ObjectMeta{
			Name:      req.Name,
			Namespace: req.Namespace,
		},
	}
	applyRequest(fn, req)
	return fn
}

func applyRequest(fn *fnv1alpha1.Function, req CreateFunctionRequest) {
	fn.Spec.Runtime = req.Runtime
	fn.Spec.Handler = req.Handler
	fn.Spec.Image = req.Image
	fn.Spec.Timeout = req.Timeout
	fn.Spec.Scaling.MinReplicas = req.MinReplicas
	fn.Spec.Scaling.MaxReplicas = req.MaxReplicas
	fn.Spec.Scaling.ScaleToZero = req.ScaleToZero
	if req.Env != nil {
		fn.Spec.Env = nil
		for k, v := range req.Env {
			fn.Spec.Env = append(fn.Spec.Env, corev1.EnvVar{Name: k, Value: v})
		}
	}
}
