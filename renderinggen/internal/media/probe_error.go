package media

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
)

// ProbeFailureKind is the stable classification of a probe that could not
// certify an artifact. It exists because "ffprobe failed" conflates two
// different verdicts: the bytes are invalid (a contract failure, deterministic)
// and the host could not read them (a timeout, a cancel, a SIGKILL — retryable
// infrastructure). The 2026-12-08 v6 render was a valid 31-minute MP4 whose
// final probe was SIGKILLed after the artifact had already been uploaded; the
// run reported FINAL_OUTPUT_INVALID and the completed render was treated as
// garbage.
type ProbeFailureKind string

const (
	// ProbeFailureTimeout: the probe exceeded its budget. The artifact was not
	// disproven; the host ran out of time.
	ProbeFailureTimeout ProbeFailureKind = "PROBE_TIMEOUT"
	// ProbeFailureCanceled: the caller's context was cancelled while probing.
	ProbeFailureCanceled ProbeFailureKind = "PROBE_CANCELED"
	// ProbeFailureKilled: the probe process died from a signal (SIGKILL from an
	// OOM killer or an external supervisor). Nothing about the bytes was
	// measured.
	ProbeFailureKilled ProbeFailureKind = "PROBE_KILLED"
	// ProbeFailureFailed: ffprobe ran and rejected the input, or its output
	// could not be decoded. This is the only kind that describes the artifact.
	ProbeFailureFailed ProbeFailureKind = "PROBE_FAILED"
)

// ProbeError carries the classification with the underlying process error.
// Callers branch on Kind (or Environment) instead of matching error strings.
type ProbeError struct {
	Kind ProbeFailureKind
	Path string
	Err  error
}

func (e *ProbeError) Error() string {
	if e == nil {
		return "probe failed"
	}
	if e.Path == "" {
		return fmt.Sprintf("ffprobe: %s: %v", e.Kind, e.Err)
	}
	return fmt.Sprintf("ffprobe %s: %s: %v", e.Path, e.Kind, e.Err)
}

func (e *ProbeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Environment reports whether the failure describes the host rather than the
// artifact. An environment failure must be retried and must never be recorded
// as an invalid output.
func (e *ProbeError) Environment() bool {
	return e != nil && e.Kind != ProbeFailureFailed
}

// classifyProbeError wraps err with the failure kind the context proves. The
// order matters: a deadline that killed the process is a timeout, not a signal
// verdict, because the budget is the cause the caller can act on.
func classifyProbeError(ctx context.Context, path string, err error) error {
	if err == nil {
		return nil
	}
	var classified *ProbeError
	if errors.As(err, &classified) {
		return err
	}
	kind := ProbeFailureFailed
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		kind = ProbeFailureTimeout
	case errors.Is(ctx.Err(), context.Canceled):
		kind = ProbeFailureCanceled
	case processWasSignaled(err):
		kind = ProbeFailureKilled
	}
	return &ProbeError{Kind: kind, Path: path, Err: err}
}

// processWasSignaled reports a child that died from a signal rather than
// exiting with a status. exec.ExitError.Sys is a syscall.WaitStatus on every
// supported platform; Signaled is false where the concept does not apply.
func processWasSignaled(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}
