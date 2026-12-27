// gpu_run.go owns the orchestration of the GPU half: resolve the policy, start
// the tail upload, build the request, execute one session and certify/hand off.
// The stages live in gpu_request.go, gpu_progress.go, gpu_session.go and
// gpu_execution_policy.go.
package processor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workerlog"
)

// progressLogInterval bounds how often a render's frame milestones reach the
// log. Every milestone still updates the progress tracker and the stall
// heartbeat; only the log line is sampled. The first and final milestone are
// always logged.
const progressLogInterval = 10 * time.Second

// renderHeartbeatInterval is how long a render may go without a frame
// milestone before the worker emits an elapsed-time heartbeat. The daemon IPC
// transport executes RENDER_JOB in one blocking call and never streams frame
// milestones.
const renderHeartbeatInterval = 15 * time.Second

// progressSummary renders a frame position as a percentage plus a linear ETA.
// A renderer that prints no milestones reports "unknown" instead of pretending
// to be at 0%.
func progressSummary(done, total int64, fps float64) string {
	if total <= 0 {
		return "unknown"
	}
	percent := float64(done) / float64(total) * 100
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	summary := fmt.Sprintf("%.1f%%", percent)
	if fps > 0 && done < total {
		remaining := time.Duration(float64(total-done)/fps) * time.Second
		summary += " eta=" + remaining.Round(time.Second).String()
	}
	return summary
}

// RunGPU performs one render session for a prepared job plus the strict-backend
// receipt gate. It is an orchestration: every decision comes from
// RenderExecutionPolicy and every stage owns its own state.
func (p *Processor) RunGPU(ctx context.Context, prepared *PreparedJob) error {
	if prepared == nil || prepared.Job == nil {
		return fmt.Errorf("processor: RunGPU requires a prepared job")
	}
	policy, err := ResolveExecutionPolicy(prepared.Job, prepared.Plan, p.executionPolicyConfig(prepared))
	if err != nil {
		return err
	}
	prepared.EffectiveBackend = policy.Backend
	if policy.CompositionRequired && !policy.VideoSourceRequired {
		// Chronon owns the physical choice: Vulkan composition followed by a
		// host-frame pipe handoff, distinct from the native source/NVENC lane.
		prepared.Metrics[metricnames.ChrononGPUCompositionPipe] = 1
	}
	metadata := planMetadataOf(prepared.Plan)
	workerlog.ByJobID(prepared.Job.ID).Statef("rendering", "canvas=%dx%d fps=%d/%d frames=%d backend=%s encoder=%s gpu_required=%t",
		metadata.Width, metadata.Height, metadata.FPSNum, metadata.FPSDen, metadata.FrameCount,
		policy.Backend, policy.HardwareEncoder, policy.GPURequired)
	tail := p.startTailUploadIfEligible(ctx, prepared, metadata)
	observer := newRenderProgressObserver(prepared.Job, p.progressTracker, policy.Backend, policy.HardwareEncoder)
	request, err := p.BuildChrononRequest(prepared, policy, observer.Observe)
	if err != nil {
		abortTail(tail)
		return err
	}
	stopHeartbeat := observer.Heartbeat(ctx)
	defer stopHeartbeat()
	prepared.baseRenderRequest = request
	var outcome RenderSessionOutcome
	if resumableRender(prepared, policy.StrictNative && policy.VideoSourceRequired && !policy.FinalComposite) {
		// Re-submitting RENDER_JOB under the same job id makes Chronon answer
		// with a duplicate-completed reply: the retry's real failure (finalize,
		// publication) is masked by the duplicate diagnostic and can never
		// finish. The artifact and its receipt already prove the render
		// completed, so this attempt continues from certification instead.
		workerlog.ByJobID(prepared.Job.ID).Warnf("attempt %d resumes from the completed render artifact; skipping RENDER_JOB", prepared.Job.Attempts)
	} else {
		outcome, err = p.ExecuteRenderSession(ctx, prepared, request, policy)
		if err != nil {
			abortTail(tail)
			return err
		}
	}
	ownership, err := p.CertifyAndHandoff(prepared, policy, outcome, observer, tail)
	if err != nil {
		abortTail(tail)
		return err
	}
	if ownership.Commit {
		prepared.TailUpload = ownership.Upload
	} else {
		abortTail(tail)
	}
	return nil
}

// resumableRender reports whether a retried attempt may continue from the
// artifact a previous attempt already completed. The receipt is written by
// Chronon after a successful render, so an output without one is a partial
// file and must never be certified. Segmented (P4) lanes keep their per-segment
// repair path and are excluded.
//
// P77-03/TR-04: existence plus a parseable receipt is not a certificate. A
// 1.1 ms "resume" was observed on Lil Baby EP03 from a truncated artifact whose
// Vulkan telemetry sidecar was absent. Resume now requires: a pass receipt
// whose byte count and digest describe THIS file, and — on a strict-native
// lane — the same bounded Vulkan telemetry gate a fresh render must pass.
// The optional strictNative argument keeps segmented and legacy callers on
// their historical contract; RunGPU passes the resolved policy.
func resumableRender(prepared *PreparedJob, strictNative ...bool) bool {
	if prepared == nil || prepared.Job == nil || prepared.Job.Attempts < 2 || len(prepared.Segments) > 0 {
		return false
	}
	info, err := os.Stat(prepared.OutputPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	receipt, err := chronon.ReadMediaReceipt(prepared.OutputPath)
	if err != nil || receipt.Verification.Status != "pass" || receipt.Output.Bytes != info.Size() {
		return false
	}
	if claim := strings.TrimSpace(receipt.Output.SHA256); claim != "" && !strings.EqualFold(claim, sha256File(prepared.OutputPath)) {
		return false
	}
	if len(strictNative) > 0 && strictNative[0] {
		if err := requireNativeVulkanTelemetry(prepared.OutputPath, 0); err != nil {
			return false
		}
	}
	return true
}

// sha256File hashes the exact bytes that would be resumed. An unreadable file
// has no identity and returns the empty string, which can never match a
// canonical 64-hex claim.
func sha256File(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// startTailUploadIfEligible starts the streaming upload exactly when the
// artifact is a fragmented overlay, the store can stage and the job is not a
// segmented or canonicalized lane.
func (p *Processor) startTailUploadIfEligible(ctx context.Context, prepared *PreparedJob, metadata planMetadata) *stagedUpload {
	if !prepared.FragmentedMP4 || !p.store.SupportsStaging() || len(prepared.Segments) > 0 ||
		isCanonicalizedOutputProfile(metadata.ProfileID) {
		return nil
	}
	return p.startTailUpload(ctx, prepared.Job.ID, prepared.OutputPath)
}

// abortTail discards a pending upload. It is nil-safe and a no-op once Finish
// committed the stream.
func abortTail(tail *stagedUpload) {
	if tail != nil {
		tail.Abort()
	}
}
