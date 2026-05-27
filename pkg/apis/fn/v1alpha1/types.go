// Package v1alpha1 contains API types for the kube-fn serverless platform.
// +groupName=fn.kube-fn.io
package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ============================================================================
// Constants
// ============================================================================

// Supported runtimes.
const (
	RuntimePython311 = "python3.11"
	RuntimePython312 = "python3.12"
	RuntimeNode18    = "nodejs18"
	RuntimeNode20    = "nodejs20"
	RuntimeGo121     = "go1.21"
	RuntimeGo122     = "go1.22"
	RuntimeJava17    = "java17"
	RuntimeJava21    = "java21"
	RuntimeRuby32    = "ruby3.2"
	RuntimeRust176   = "rust1.76"
	RuntimeRust185   = "rust1.85"
	RuntimeWASM      = "wasm"
)

// Builder types.
const (
	BuilderBuildpacks = "buildpacks"
	BuilderKaniko     = "kaniko"
	BuilderBuildKit   = "buildkit"
)

// Trigger types.
const (
	TriggerHTTP    = "http"
	TriggerKafka   = "kafka"
	TriggerNATS    = "nats"
	TriggerCron    = "cron"
	TriggerWebhook = "webhook"
)

// Autoscaler providers.
const (
	AutoscalerHPA  = "hpa"
	AutoscalerKEDA = "keda"
)

// Condition types for Function.
const (
	FunctionReady     = "Ready"
	FunctionDeployed  = "Deployed"
	FunctionBuildable = "Buildable"
	FunctionScalable  = "Scalable"
)

// Condition types for Revision.
const (
	RevisionReady  = "Ready"
	RevisionActive = "Active"
)

// Condition types for Trigger.
const (
	TriggerActive    = "Active"
	TriggerConnected = "Connected"
)

// Build phases.
const (
	BuildPhasePending  = "Pending"
	BuildPhaseBuilding = "Building"
	BuildPhasePushed   = "Pushed"
	BuildPhaseFailed   = "Failed"
)

// Revision phases.
const (
	RevisionPhaseDeploying = "Deploying"
	RevisionPhaseActive    = "Active"
	RevisionPhaseInactive  = "Inactive"
	RevisionPhaseFailed    = "Failed"
)

// ============================================================================
// Function CRD
// ============================================================================

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:subresource:scale:specpath=.spec.scaling.minReplicas,statuspath=.status.readyReplicas
// +kubebuilder:resource:shortName=fn,categories=kube-fn
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.spec.runtime`
// +kubebuilder:printcolumn:name="Status",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].reason`
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.status.url`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Function struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunctionSpec   `json:"spec,omitempty"`
	Status FunctionStatus `json:"status,omitempty"`
}

// FunctionSpec defines the desired state of a Function.
type FunctionSpec struct {
	// Runtime is the language runtime. One of: python3.11, python3.12, nodejs18, nodejs20,
	// go1.21, go1.22, java17, java21, ruby3.2, rust1.76, rust1.85, wasm.
	// +kubebuilder:validation:Enum=python3.11;python3.12;nodejs18;nodejs20;go1.21;go1.22;java17;java21;ruby3.2;rust1.76;rust1.85;wasm
	Runtime string `json:"runtime"`

	// Handler is the entrypoint for the function (e.g. "app.handler").
	// +kubebuilder:validation:MinLength=1
	Handler string `json:"handler"`

	// Image is the pre-built container image. Mutually exclusive with Build.
	// +optional
	Image string `json:"image,omitempty"`

	// Env contains environment variables injected into the function container.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// EnvFrom loads environment variables from Secrets or ConfigMaps.
	// +optional
	EnvFrom []corev1.EnvFromSource `json:"envFrom,omitempty"`

	// Resources specifies CPU and memory requests/limits.
	// +optional
	Resources FunctionResources `json:"resources,omitempty"`

	// Scaling defines autoscaling behaviour.
	// +optional
	Scaling ScalingSpec `json:"scaling,omitempty"`

	// Triggers defines the event sources that invoke this function.
	// +optional
	Triggers []TriggerSpec `json:"triggers,omitempty"`

	// Build configures how the function source is built into an image.
	// +optional
	Build *BuildSpec `json:"build,omitempty"`

	// Traffic defines the traffic split across revisions for canary deployments.
	// Weights must sum to 100. When empty, 100% routes to the current revision.
	// +optional
	Traffic []RevisionTraffic `json:"traffic,omitempty"`

	// RevisionHistoryLimit is the number of old Revisions to retain. Default 10.
	// +kubebuilder:default=10
	// +optional
	RevisionHistoryLimit int32 `json:"revisionHistoryLimit,omitempty"`

	// ServiceAccountName is the Kubernetes ServiceAccount the function pod runs as.
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// Timeout is the maximum function execution time in seconds. Default 30.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=900
	// +kubebuilder:default=30
	// +optional
	Timeout int32 `json:"timeout,omitempty"`

	// Concurrency is the maximum number of concurrent requests per replica. Default 100.
	// +kubebuilder:default=100
	// +optional
	Concurrency int32 `json:"concurrency,omitempty"`
}

// FunctionResources holds CPU/memory resource requirements.
type FunctionResources struct {
	// Requests are the minimum resources required.
	// +optional
	Requests corev1.ResourceList `json:"requests,omitempty"`

	// Limits are the maximum resources allowed.
	// +optional
	Limits corev1.ResourceList `json:"limits,omitempty"`

	// GPU configures GPU resource scheduling (nvidia.com/gpu).
	// +optional
	GPU *GPUSpec `json:"gpu,omitempty"`
}

// GPUSpec defines GPU scheduling requirements.
type GPUSpec struct {
	// Count is the number of GPU devices to allocate.
	// +kubebuilder:validation:Minimum=1
	Count int64 `json:"count"`

	// Type is the GPU model label selector (e.g. "nvidia-a100").
	// +optional
	Type string `json:"type,omitempty"`
}

// ScalingSpec controls horizontal and scale-to-zero behaviour.
type ScalingSpec struct {
	// MinReplicas is the lower bound. Set to 0 for scale-to-zero.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=1000
	// +kubebuilder:default=0
	// +optional
	MinReplicas int32 `json:"minReplicas,omitempty"`

	// MaxReplicas is the upper bound.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=1000
	// +kubebuilder:default=10
	// +optional
	MaxReplicas int32 `json:"maxReplicas,omitempty"`

	// TargetCPUUtilization is the target CPU utilization percentage. Default 70.
	// +kubebuilder:default=70
	// +optional
	TargetCPUUtilization int32 `json:"targetCPUUtilization,omitempty"`

	// TargetConcurrency is the target in-flight request count per replica.
	// +optional
	TargetConcurrency *int32 `json:"targetConcurrency,omitempty"`

	// ScaleToZero enables scale-to-zero. Requires MinReplicas=0.
	// +kubebuilder:default=true
	// +optional
	ScaleToZero bool `json:"scaleToZero,omitempty"`

	// CooldownSeconds is the idle period before scaling to zero. Default 60.
	// +kubebuilder:default=60
	// +optional
	CooldownSeconds int32 `json:"cooldownSeconds,omitempty"`

	// ColdStartBufferReplicas keeps this many warm replicas to reduce cold starts.
	// Only effective when ScaleToZero is false.
	// +optional
	ColdStartBufferReplicas int32 `json:"coldStartBufferReplicas,omitempty"`

	// Provider is the autoscaler backend. One of: hpa, keda. Default keda.
	// +kubebuilder:validation:Enum=hpa;keda
	// +kubebuilder:default=keda
	// +optional
	Provider string `json:"provider,omitempty"`
}

// TriggerSpec defines an event source for the function.
type TriggerSpec struct {
	// Name is the unique trigger name within this function.
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Type is the trigger kind.
	// +kubebuilder:validation:Enum=http;kafka;nats;cron;webhook
	Type string `json:"type"`

	// HTTP configures an HTTP trigger.
	// +optional
	HTTP *HTTPTriggerSpec `json:"http,omitempty"`

	// Kafka configures a Kafka trigger.
	// +optional
	Kafka *KafkaTriggerSpec `json:"kafka,omitempty"`

	// NATS configures a NATS trigger.
	// +optional
	NATS *NATSTriggerSpec `json:"nats,omitempty"`

	// Cron configures a cron trigger.
	// +optional
	Cron *CronTriggerSpec `json:"cron,omitempty"`

	// Webhook configures a webhook trigger.
	// +optional
	Webhook *WebhookTriggerSpec `json:"webhook,omitempty"`
}

// HTTPTriggerSpec configures HTTP-based invocation.
type HTTPTriggerSpec struct {
	// Path is the URL path (e.g. "/hello"). Default "/".
	// +kubebuilder:default="/"
	// +optional
	Path string `json:"path,omitempty"`

	// Methods is the list of allowed HTTP methods. Default ["GET","POST"].
	// +optional
	Methods []string `json:"methods,omitempty"`

	// CORS enables cross-origin resource sharing headers.
	// +optional
	CORS bool `json:"cors,omitempty"`

	// Auth requires a valid JWT bearer token.
	// +optional
	Auth bool `json:"auth,omitempty"`

	// Timeout overrides the function timeout for this trigger.
	// +optional
	Timeout int32 `json:"timeout,omitempty"`
}

// KafkaTriggerSpec configures Kafka-based invocation via KEDA.
type KafkaTriggerSpec struct {
	// Brokers is the comma-separated list of bootstrap servers.
	Brokers []string `json:"brokers"`

	// Topic is the Kafka topic to consume from.
	Topic string `json:"topic"`

	// ConsumerGroup is the Kafka consumer group ID.
	ConsumerGroup string `json:"consumerGroup"`

	// LagThreshold is the consumer lag per partition that triggers scaling.
	// +kubebuilder:default=10
	// +optional
	LagThreshold int64 `json:"lagThreshold,omitempty"`

	// SASL configures SASL authentication.
	// +optional
	SASL *KafkaSASLSpec `json:"sasl,omitempty"`

	// TLS enables TLS.
	// +optional
	TLS bool `json:"tls,omitempty"`
}

// KafkaSASLSpec holds Kafka SASL credentials.
type KafkaSASLSpec struct {
	// Mechanism is the SASL mechanism: PLAIN, SCRAM-SHA-256, SCRAM-SHA-512.
	Mechanism string `json:"mechanism"`

	// UsernameSecretRef references the Secret key for the username.
	UsernameSecretRef corev1.SecretKeySelector `json:"usernameSecretRef"`

	// PasswordSecretRef references the Secret key for the password.
	PasswordSecretRef corev1.SecretKeySelector `json:"passwordSecretRef"`
}

// NATSTriggerSpec configures NATS-based invocation via KEDA.
type NATSTriggerSpec struct {
	// URL is the NATS server URL (e.g. "nats://nats:4222").
	URL string `json:"url"`

	// Subject is the NATS subject to subscribe to.
	Subject string `json:"subject"`

	// QueueGroup is the NATS queue group for load balancing.
	// +optional
	QueueGroup string `json:"queueGroup,omitempty"`

	// MaxMessages triggers scale-up when pending messages exceed this threshold.
	// +kubebuilder:default=10
	// +optional
	MaxMessages int64 `json:"maxMessages,omitempty"`

	// CredentialsSecretRef references a Secret containing NATS credentials.
	// +optional
	CredentialsSecretRef *corev1.SecretKeySelector `json:"credentialsSecretRef,omitempty"`
}

// CronTriggerSpec configures scheduled invocation.
type CronTriggerSpec struct {
	// Schedule is a standard cron expression (e.g. "0 * * * *").
	Schedule string `json:"schedule"`

	// Timezone for the cron schedule. Default "UTC".
	// +kubebuilder:default="UTC"
	// +optional
	Timezone string `json:"timezone,omitempty"`

	// DesiredReplicas is the number of replicas to spin up during the cron window.
	// +kubebuilder:default=1
	// +optional
	DesiredReplicas int32 `json:"desiredReplicas,omitempty"`
}

// WebhookTriggerSpec configures webhook-based invocation.
type WebhookTriggerSpec struct {
	// Path is the webhook URL path.
	Path string `json:"path"`

	// SecretRef references a Secret containing the webhook signing secret.
	// +optional
	SecretRef *corev1.SecretKeySelector `json:"secretRef,omitempty"`

	// Events is the list of event types to accept (e.g. ["push","pull_request"]).
	// +optional
	Events []string `json:"events,omitempty"`
}

// BuildSpec configures how the function source code is built.
type BuildSpec struct {
	// Source specifies where to fetch the source code.
	Source BuildSource `json:"source"`

	// Builder selects the build backend.
	// +kubebuilder:validation:Enum=buildpacks;kaniko;buildkit
	// +kubebuilder:default=buildpacks
	// +optional
	Builder string `json:"builder,omitempty"`

	// BuilderImage overrides the default builder image (for buildpacks).
	// +optional
	BuilderImage string `json:"builderImage,omitempty"`

	// PushTo configures the image registry target.
	PushTo ImagePushSpec `json:"pushTo"`

	// BuildArgs are arbitrary key=value arguments passed to the builder.
	// +optional
	BuildArgs map[string]string `json:"buildArgs,omitempty"`

	// CacheEnabled enables builder-level caching. Default true.
	// +kubebuilder:default=true
	// +optional
	CacheEnabled bool `json:"cacheEnabled,omitempty"`
}

// BuildSource specifies where the function source code lives.
type BuildSource struct {
	// Git configures source from a Git repository.
	// +optional
	Git *GitSource `json:"git,omitempty"`

	// Upload references a ConfigMap containing the source tarball.
	// +optional
	Upload *UploadSource `json:"upload,omitempty"`
}

// GitSource references a Git repository.
type GitSource struct {
	// URL is the Git clone URL.
	URL string `json:"url"`

	// Branch to clone. Default "main".
	// +kubebuilder:default=main
	// +optional
	Branch string `json:"branch,omitempty"`

	// Commit SHA to pin to. Overrides Branch if set.
	// +optional
	Commit string `json:"commit,omitempty"`

	// CredentialsSecretRef references a Secret with Git credentials (SSH key or token).
	// +optional
	CredentialsSecretRef *corev1.LocalObjectReference `json:"credentialsSecretRef,omitempty"`
}

// UploadSource references an uploaded source archive.
type UploadSource struct {
	// ConfigMapRef names the ConfigMap holding the source tarball (base64-encoded).
	ConfigMapRef corev1.LocalObjectReference `json:"configMapRef"`
}

// ImagePushSpec configures the registry target for the built image.
type ImagePushSpec struct {
	// Registry is the registry hostname (e.g. "ghcr.io").
	Registry string `json:"registry"`

	// ImageName is the repository path (e.g. "myorg/myapp").
	ImageName string `json:"imageName"`

	// CredentialsSecretRef references a docker-registry Secret.
	// +optional
	CredentialsSecretRef *corev1.LocalObjectReference `json:"credentialsSecretRef,omitempty"`

	// Insecure disables TLS verification for the registry.
	// +optional
	Insecure bool `json:"insecure,omitempty"`
}

// RevisionTraffic defines a traffic weight for a named revision.
type RevisionTraffic struct {
	// RevisionName is the name of the Revision to route to.
	RevisionName string `json:"revisionName"`

	// Weight is the percentage of traffic (0-100). All weights must sum to 100.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	Weight int32 `json:"weight"`
}

// FunctionStatus represents the observed state of a Function.
type FunctionStatus struct {
	// Conditions describe the current state of the Function.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// CurrentRevision is the name of the most recently deployed Revision.
	// +optional
	CurrentRevision string `json:"currentRevision,omitempty"`

	// PreviousRevision is the name of the prior Revision (for rollback).
	// +optional
	PreviousRevision string `json:"previousRevision,omitempty"`

	// ReadyReplicas is the number of replicas currently serving traffic.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// URL is the HTTPS endpoint for invoking the function.
	// +optional
	URL string `json:"url,omitempty"`

	// LastDeployedAt is the timestamp of the most recent successful deployment.
	// +optional
	LastDeployedAt *metav1.Time `json:"lastDeployedAt,omitempty"`

	// ObservedGeneration is the last processed spec generation.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
type FunctionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Function `json:"items"`
}

// ============================================================================
// Revision CRD
// ============================================================================

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=fnrev,categories=kube-fn
// +kubebuilder:printcolumn:name="Function",type=string,JSONPath=`.spec.functionRef`
// +kubebuilder:printcolumn:name="Runtime",type=string,JSONPath=`.spec.config.runtime`
// +kubebuilder:printcolumn:name="Traffic",type=integer,JSONPath=`.spec.trafficWeight`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Revision struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   RevisionSpec   `json:"spec,omitempty"`
	Status RevisionStatus `json:"status,omitempty"`
}

// RevisionSpec is immutable after creation.
type RevisionSpec struct {
	// FunctionRef is the name of the parent Function.
	FunctionRef string `json:"functionRef"`

	// Image is the fully-qualified container image including digest.
	Image string `json:"image"`

	// Config is a snapshot of the FunctionSpec at the time this Revision was created.
	Config FunctionSpec `json:"config"`

	// TrafficWeight is the percentage of traffic routed to this Revision (0-100).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	TrafficWeight int32 `json:"trafficWeight"`

	// RevisionNumber is a monotonically increasing revision counter.
	RevisionNumber int64 `json:"revisionNumber"`
}

// RevisionStatus represents the observed state of a Revision.
type RevisionStatus struct {
	// Phase is the lifecycle phase.
	// +optional
	Phase string `json:"phase,omitempty"`

	// ReadyReplicas is the number of ready pods for this revision.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// Conditions describe the current state.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// CreatedAt is when this revision became active.
	// +optional
	CreatedAt *metav1.Time `json:"createdAt,omitempty"`
}

// +kubebuilder:object:root=true
type RevisionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Revision `json:"items"`
}

// ============================================================================
// Trigger CRD
// ============================================================================

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=fntrig,categories=kube-fn
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.type`
// +kubebuilder:printcolumn:name="Function",type=string,JSONPath=`.spec.functionRef`
// +kubebuilder:printcolumn:name="Active",type=boolean,JSONPath=`.status.active`
// +kubebuilder:printcolumn:name="Endpoint",type=string,JSONPath=`.status.endpoint`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Trigger struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TriggerCRDSpec   `json:"spec,omitempty"`
	Status TriggerCRDStatus `json:"status,omitempty"`
}

// TriggerCRDSpec defines the desired state of a Trigger.
type TriggerCRDSpec struct {
	// FunctionRef is the name of the Function to invoke.
	FunctionRef string `json:"functionRef"`

	// Namespace of the referenced function. Defaults to Trigger's namespace.
	// +optional
	FunctionNamespace string `json:"functionNamespace,omitempty"`

	// Type is the trigger kind.
	// +kubebuilder:validation:Enum=http;kafka;nats;cron;webhook
	Type string `json:"type"`

	// HTTP configures an HTTP trigger.
	// +optional
	HTTP *HTTPTriggerSpec `json:"http,omitempty"`

	// Kafka configures a Kafka trigger.
	// +optional
	Kafka *KafkaTriggerSpec `json:"kafka,omitempty"`

	// NATS configures a NATS trigger.
	// +optional
	NATS *NATSTriggerSpec `json:"nats,omitempty"`

	// Cron configures a cron trigger.
	// +optional
	Cron *CronTriggerSpec `json:"cron,omitempty"`

	// Webhook configures a webhook trigger.
	// +optional
	Webhook *WebhookTriggerSpec `json:"webhook,omitempty"`
}

// TriggerCRDStatus represents the observed state of a Trigger.
type TriggerCRDStatus struct {
	// Active is true when the trigger is actively processing events.
	// +optional
	Active bool `json:"active,omitempty"`

	// Endpoint is the publicly reachable URL (for HTTP/webhook triggers).
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// LastFired is the timestamp of the most recent invocation.
	// +optional
	LastFired *metav1.Time `json:"lastFired,omitempty"`

	// Conditions describe the current state.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
type TriggerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Trigger `json:"items"`
}

// ============================================================================
// FunctionBuild CRD
// ============================================================================

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=fnbuild,categories=kube-fn
// +kubebuilder:printcolumn:name="Function",type=string,JSONPath=`.spec.functionRef`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type FunctionBuild struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunctionBuildSpec   `json:"spec,omitempty"`
	Status FunctionBuildStatus `json:"status,omitempty"`
}

// FunctionBuildSpec defines the desired build.
type FunctionBuildSpec struct {
	// FunctionRef is the name of the Function to build.
	FunctionRef string `json:"functionRef"`

	// Source specifies the source code location.
	Source BuildSource `json:"source"`

	// Builder selects the build backend.
	// +kubebuilder:validation:Enum=buildpacks;kaniko;buildkit
	// +kubebuilder:default=buildpacks
	// +optional
	Builder string `json:"builder,omitempty"`

	// BuilderImage overrides the default builder image.
	// +optional
	BuilderImage string `json:"builderImage,omitempty"`

	// PushTo configures the registry target.
	PushTo ImagePushSpec `json:"pushTo"`

	// BuildArgs are extra build arguments.
	// +optional
	BuildArgs map[string]string `json:"buildArgs,omitempty"`

	// Resources for the build Job pod.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// NoCache disables layer caching.
	// +optional
	NoCache bool `json:"noCache,omitempty"`
}

// FunctionBuildStatus represents the observed build state.
type FunctionBuildStatus struct {
	// Phase is the build lifecycle phase.
	// +optional
	Phase string `json:"phase,omitempty"`

	// ImageDigest is the sha256 digest of the built image.
	// +optional
	ImageDigest string `json:"imageDigest,omitempty"`

	// ImageURI is the fully-qualified image URI including digest.
	// +optional
	ImageURI string `json:"imageURI,omitempty"`

	// StartedAt is when the build Job was created.
	// +optional
	StartedAt *metav1.Time `json:"startedAt,omitempty"`

	// CompletedAt is when the build finished (success or failure).
	// +optional
	CompletedAt *metav1.Time `json:"completedAt,omitempty"`

	// JobRef is the name of the Kubernetes Job running the build.
	// +optional
	JobRef string `json:"jobRef,omitempty"`

	// Message contains a human-readable status or error message.
	// +optional
	Message string `json:"message,omitempty"`

	// Conditions describe the current state.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
type FunctionBuildList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FunctionBuild `json:"items"`
}

// ============================================================================
// DefaultResourceRequirements returns sensible defaults if unset.
// ============================================================================

func DefaultResourceRequirements() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("1000m"),
			corev1.ResourceMemory: resource.MustParse("512Mi"),
		},
	}
}
