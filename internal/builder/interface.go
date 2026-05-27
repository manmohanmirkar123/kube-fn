package builder

import (
	"context"
	"io"
	"time"
)

// Builder is the interface all build backends implement.
type Builder interface {
	Build(ctx context.Context, req BuildRequest) (*BuildResult, error)
	StreamLogs(ctx context.Context, buildID string) (io.ReadCloser, error)
	Cancel(ctx context.Context, buildID string) error
}

// BuildRequest carries all parameters for a build.
type BuildRequest struct {
	ID          string
	Name        string
	Namespace   string
	SourceTar   io.Reader
	Runtime     string
	Handler     string
	RegistryURL string
	ImageName   string
	Tag         string
	BuildArgs   map[string]string
	CacheFrom   string
	NoCache     bool
	BuilderImage string
	Resources   BuildResources
}

// BuildResources sets resource limits for the build job.
type BuildResources struct {
	CPURequest    string
	MemoryRequest string
	CPULimit      string
	MemoryLimit   string
}

// BuildResult holds the outcome of a successful build.
type BuildResult struct {
	ImageDigest string
	ImageURI    string
	Duration    time.Duration
	Logs        string
}

// Phase represents the build lifecycle.
type Phase string

const (
	PhasePending  Phase = "Pending"
	PhaseBuilding Phase = "Building"
	PhasePushed   Phase = "Pushed"
	PhaseFailed   Phase = "Failed"
)
