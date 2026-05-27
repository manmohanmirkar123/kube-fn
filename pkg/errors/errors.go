package errors

import "fmt"

// ErrFunctionNotFound is returned when a function cannot be found.
type ErrFunctionNotFound struct {
	Name      string
	Namespace string
}

func (e *ErrFunctionNotFound) Error() string {
	return fmt.Sprintf("function %q not found in namespace %q", e.Name, e.Namespace)
}

// ErrRevisionNotFound is returned when a revision cannot be found.
type ErrRevisionNotFound struct {
	Name         string
	Namespace    string
	RevisionName string
}

func (e *ErrRevisionNotFound) Error() string {
	return fmt.Sprintf("revision %q of function %q not found in namespace %q",
		e.RevisionName, e.Name, e.Namespace)
}

// ErrBuildFailed is returned when a function build fails.
type ErrBuildFailed struct {
	Name      string
	Namespace string
	Reason    string
	Cause     error
}

func (e *ErrBuildFailed) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("build failed for function %q in namespace %q: %s: %v",
			e.Name, e.Namespace, e.Reason, e.Cause)
	}
	return fmt.Sprintf("build failed for function %q in namespace %q: %s",
		e.Name, e.Namespace, e.Reason)
}

func (e *ErrBuildFailed) Unwrap() error { return e.Cause }

// ErrDeploymentFailed is returned when deploying a function fails.
type ErrDeploymentFailed struct {
	Name      string
	Namespace string
	Reason    string
	Cause     error
}

func (e *ErrDeploymentFailed) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("deployment failed for function %q in namespace %q: %s: %v",
			e.Name, e.Namespace, e.Reason, e.Cause)
	}
	return fmt.Sprintf("deployment failed for function %q in namespace %q: %s",
		e.Name, e.Namespace, e.Reason)
}

func (e *ErrDeploymentFailed) Unwrap() error { return e.Cause }

// ErrScalingFailed is returned when scaling a function fails.
type ErrScalingFailed struct {
	Name      string
	Namespace string
	Reason    string
	Cause     error
}

func (e *ErrScalingFailed) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("scaling failed for function %q in namespace %q: %s: %v",
			e.Name, e.Namespace, e.Reason, e.Cause)
	}
	return fmt.Sprintf("scaling failed for function %q in namespace %q: %s",
		e.Name, e.Namespace, e.Reason)
}

func (e *ErrScalingFailed) Unwrap() error { return e.Cause }

// ErrAuthFailed is returned when authentication or authorization fails.
type ErrAuthFailed struct {
	Reason string
	Cause  error
}

func (e *ErrAuthFailed) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("authentication failed: %s: %v", e.Reason, e.Cause)
	}
	return fmt.Sprintf("authentication failed: %s", e.Reason)
}

func (e *ErrAuthFailed) Unwrap() error { return e.Cause }

// ErrInvalidConfig is returned when the function configuration is invalid.
type ErrInvalidConfig struct {
	Field  string
	Reason string
}

func (e *ErrInvalidConfig) Error() string {
	return fmt.Sprintf("invalid configuration: field %q: %s", e.Field, e.Reason)
}
