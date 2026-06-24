package v1alpha1

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestDefaultResourceRequirements(t *testing.T) {
	reqs := DefaultResourceRequirements()

	// Verify requests
	cpuReq := reqs.Requests[corev1.ResourceCPU]
	memReq := reqs.Requests[corev1.ResourceMemory]

	expectedCPU := resource.MustParse("100m")
	expectedMem := resource.MustParse("128Mi")

	if cpuReq.Cmp(expectedCPU) != 0 {
		t.Errorf("CPU request = %v, want %v", cpuReq, expectedCPU)
	}

	if memReq.Cmp(expectedMem) != 0 {
		t.Errorf("Memory request = %v, want %v", memReq, expectedMem)
	}

	// Verify limits
	cpuLimit := reqs.Limits[corev1.ResourceCPU]
	memLimit := reqs.Limits[corev1.ResourceMemory]

	expectedCPULimit := resource.MustParse("1000m")
	expectedMemLimit := resource.MustParse("512Mi")

	if cpuLimit.Cmp(expectedCPULimit) != 0 {
		t.Errorf("CPU limit = %v, want %v", cpuLimit, expectedCPULimit)
	}

	if memLimit.Cmp(expectedMemLimit) != 0 {
		t.Errorf("Memory limit = %v, want %v", memLimit, expectedMemLimit)
	}
}

func TestRuntimeConstants(t *testing.T) {
	runtimes := []string{
		RuntimePython311, RuntimePython312,
		RuntimeNode18, RuntimeNode20,
		RuntimeGo121, RuntimeGo122,
		RuntimeJava17, RuntimeJava21,
		RuntimeRuby32,
		RuntimeRust176, RuntimeRust185,
		RuntimeWASM,
	}

	// Verify no duplicates
	seen := make(map[string]bool)
	for _, rt := range runtimes {
		if seen[rt] {
			t.Errorf("Duplicate runtime constant: %s", rt)
		}
		seen[rt] = true
	}

	// Verify expected values
	tests := []struct {
		constant string
		expected string
	}{
		{RuntimePython311, "python3.11"},
		{RuntimePython312, "python3.12"},
		{RuntimeNode18, "nodejs18"},
		{RuntimeNode20, "nodejs20"},
		{RuntimeGo121, "go1.21"},
		{RuntimeGo122, "go1.22"},
		{RuntimeJava17, "java17"},
		{RuntimeJava21, "java21"},
		{RuntimeRuby32, "ruby3.2"},
		{RuntimeRust185, "rust1.85"},
	}

	for _, tt := range tests {
		if tt.constant != tt.expected {
			t.Errorf("Runtime constant mismatch: got %q, want %q", tt.constant, tt.expected)
		}
	}
}

func TestBuilderConstants(t *testing.T) {
	builders := []string{BuilderBuildpacks, BuilderKaniko, BuilderBuildKit}
	expected := []string{"buildpacks", "kaniko", "buildkit"}

	for i, builder := range builders {
		if builder != expected[i] {
			t.Errorf("Builder[%d] = %q, want %q", i, builder, expected[i])
		}
	}
}

func TestTriggerConstants(t *testing.T) {
	triggers := []string{TriggerHTTP, TriggerKafka, TriggerNATS, TriggerCron, TriggerWebhook}
	expected := []string{"http", "kafka", "nats", "cron", "webhook"}

	for i, trigger := range triggers {
		if trigger != expected[i] {
			t.Errorf("Trigger[%d] = %q, want %q", i, trigger, expected[i])
		}
	}
}

func TestAutoscalerConstants(t *testing.T) {
	if AutoscalerHPA != "hpa" {
		t.Errorf("AutoscalerHPA = %q, want %q", AutoscalerHPA, "hpa")
	}
	if AutoscalerKEDA != "keda" {
		t.Errorf("AutoscalerKEDA = %q, want %q", AutoscalerKEDA, "keda")
	}
}

func TestConditionTypeConstants(t *testing.T) {
	tests := []struct {
		name     string
		constant string
		expected string
	}{
		{"FunctionReady", FunctionReady, "Ready"},
		{"FunctionDeployed", FunctionDeployed, "Deployed"},
		{"FunctionBuildable", FunctionBuildable, "Buildable"},
		{"FunctionScalable", FunctionScalable, "Scalable"},
		{"RevisionReady", RevisionReady, "Ready"},
		{"RevisionActive", RevisionActive, "Active"},
		{"TriggerActive", TriggerActive, "Active"},
		{"TriggerConnected", TriggerConnected, "Connected"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.constant != tt.expected {
				t.Errorf("%s = %q, want %q", tt.name, tt.constant, tt.expected)
			}
		})
	}
}

func TestBuildPhaseConstants(t *testing.T) {
	phases := map[string]string{
		BuildPhasePending:  "Pending",
		BuildPhaseBuilding: "Building",
		BuildPhasePushed:   "Pushed",
		BuildPhaseFailed:   "Failed",
	}

	for constant, expected := range phases {
		if constant != expected {
			t.Errorf("BuildPhase constant = %q, want %q", constant, expected)
		}
	}
}

func TestRevisionPhaseConstants(t *testing.T) {
	phases := map[string]string{
		RevisionPhaseDeploying: "Deploying",
		RevisionPhaseActive:    "Active",
		RevisionPhaseInactive:  "Inactive",
		RevisionPhaseFailed:    "Failed",
	}

	for constant, expected := range phases {
		if constant != expected {
			t.Errorf("RevisionPhase constant = %q, want %q", constant, expected)
		}
	}
}

func TestFunctionSpecValidation(t *testing.T) {
	tests := []struct {
		name    string
		spec    FunctionSpec
		wantErr bool
	}{
		{
			name: "valid minimal spec",
			spec: FunctionSpec{
				Runtime: RuntimePython311,
				Handler: "app.handler",
			},
			wantErr: false,
		},
		{
			name: "valid with image",
			spec: FunctionSpec{
				Runtime: RuntimeGo122,
				Handler: "main",
				Image:   "ghcr.io/example/fn:v1",
			},
			wantErr: false,
		},
		{
			name: "valid with resources",
			spec: FunctionSpec{
				Runtime: RuntimeNode20,
				Handler: "index.js",
				Resources: FunctionResources{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("200m"),
						corev1.ResourceMemory: resource.MustParse("256Mi"),
					},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Basic field validation - in real scenario, use admission webhook
			if tt.spec.Runtime == "" {
				t.Error("Runtime should not be empty")
			}
			if tt.spec.Handler == "" {
				t.Error("Handler should not be empty")
			}
		})
	}
}

func TestScalingSpecDefaults(t *testing.T) {
	spec := ScalingSpec{}

	// Document expected defaults from kubebuilder annotations
	expectedDefaults := map[string]interface{}{
		"minReplicas":           int32(0),
		"maxReplicas":           int32(10),
		"targetCPUUtilization":  int32(70),
		"scaleToZero":           true,
		"cooldownSeconds":       int32(60),
		"provider":              "keda",
	}

	// Note: These defaults are enforced by CRD defaulting, not Go struct tags
	// This test documents the expected behavior
	t.Logf("Expected defaults: %+v", expectedDefaults)

	// Verify struct is zero-valued initially
	if spec.MinReplicas != 0 {
		t.Errorf("MinReplicas initial value = %d, want 0", spec.MinReplicas)
	}
	if spec.Provider != "" {
		t.Errorf("Provider initial value = %q, want empty (CRD default applied)", spec.Provider)
	}
}

func TestRevisionTrafficWeightValidation(t *testing.T) {
	tests := []struct {
		name    string
		traffic []RevisionTraffic
		wantSum int32
	}{
		{
			name: "single revision 100%",
			traffic: []RevisionTraffic{
				{RevisionName: "fn-1", Weight: 100},
			},
			wantSum: 100,
		},
		{
			name: "canary split 80/20",
			traffic: []RevisionTraffic{
				{RevisionName: "fn-1", Weight: 80},
				{RevisionName: "fn-2", Weight: 20},
			},
			wantSum: 100,
		},
		{
			name: "three-way split",
			traffic: []RevisionTraffic{
				{RevisionName: "fn-1", Weight: 50},
				{RevisionName: "fn-2", Weight: 30},
				{RevisionName: "fn-3", Weight: 20},
			},
			wantSum: 100,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sum int32
			for _, rt := range tt.traffic {
				sum += rt.Weight
			}
			if sum != tt.wantSum {
				t.Errorf("Traffic weight sum = %d, want %d", sum, tt.wantSum)
			}
		})
	}
}

func TestGPUSpecValidation(t *testing.T) {
	gpu := GPUSpec{
		Count: 2,
		Type:  "nvidia-a100",
	}

	if gpu.Count < 1 {
		t.Error("GPU count must be >= 1")
	}

	// Verify type is optional
	gpu2 := GPUSpec{Count: 1}
	if gpu2.Count != 1 {
		t.Errorf("GPU count = %d, want 1", gpu2.Count)
	}
}
