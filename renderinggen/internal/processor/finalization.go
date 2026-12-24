package processor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/drive"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/leaserenew"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
)

// parentProbeBudget bounds the structural probe of an assembled parent. The
// metadata probe is a sub-second read; the budget exists so a probe that
// degenerates into a full decode (a container without nb_frames and no known
// count) fails as a classified PROBE_TIMEOUT instead of holding the lease until
// the worker is killed. The 2026-12-08 v6 render was a valid 31-minute MP4
// whose final probe was SIGKILLed after the artifact had already been uploaded.
const parentProbeBudget = 2 * time.Minute

// ParentFinalizer is the minimal orchestration boundary for assembling a
// completed chunk parent. Queue ownership is acquired atomically before any
// media work begins.
type ParentQueue interface {
	ClaimFinalization(context.Context, string) (*queue.Job, bool, error)
	Children(context.Context, string) ([]*queue.Job, error)
	Complete(context.Context, string, int64, queue.Artifact) error
	Rendered(context.Context, string, int64, string, queue.Artifact) error
	FailPermanently(context.Context, string, int64, string) error
	Renew(context.Context, string, int64) error
}

type ParentFinalizer struct {
	queue     ParentQueue
	store     *storage.Client
	assembler chronon.Assembler
	publisher drive.Publisher
	workerID  string
	outputDir string
	// probeFile certifies the assembled parent's structural facts. It is a
	// field so tests can substitute a probe without ffprobe; production uses
	// media.ProbeFileWithKnownFrameCount, the same prober that certifies a
	// rendered segment. The count argument is the plan's certified canvas
	// duration: a fragmented parent without nb_frames must never pay a full
	// -count_frames decode of a 30-minute artifact just to re-derive it.
	probeFile func(context.Context, string, int) (media.ProbeResult, error)
	// leaseRenewAttempts/Backoff carry the shared lease renewal budget, the
	// same policy the worker pools use. A single transient queue blip must
	// not abort a long parent assembly.
	leaseRenewAttempts int
	leaseRenewBackoff  time.Duration
}

func NewParentFinalizer(q ParentQueue, store *storage.Client, assembler chronon.Assembler, publisher drive.Publisher, workerID, outputDir string) *ParentFinalizer {
	return &ParentFinalizer{
		queue:              q,
		store:              store,
		assembler:          assembler,
		publisher:          publisher,
		workerID:           workerID,
		outputDir:          outputDir,
		probeFile:          media.ProbeFileWithKnownFrameCount,
		leaseRenewAttempts: 3,
		leaseRenewBackoff:  2 * time.Second,
	}
}

// Finalize attempts one parent finalization for a caller that already knows the
// frame range the child family must cover. It returns finalized=false when
// children are incomplete or another worker owns finalization.
//
// The validation happens twice — once against the pre-claim read, once against
// a fresh read after the atomic claim — so a child family that changes between
// the optimistic check and the ownership hand-off is re-checked before any
// assembly work. ValidateChildren needs no expected-count parameter: dense
// chunk indices plus exact half-open frame coverage of [start, end) are the
// verifiable completeness contract (see queue.ValidateChildren).
func (f *ParentFinalizer) Finalize(ctx context.Context, parentID string, start, end int64) (bool, queue.Artifact, error) {
	children, err := f.queue.Children(ctx, parentID)
	if err != nil {
		return false, queue.Artifact{}, err
	}
	return f.finalize(ctx, parentID, start, end, children)
}

// FinalizeFromChildren is the worker's completion-path entry point. The
// expected frame range is derived from the family read and validated again
// after the atomic claim. Families with no ranges are ordinary run-correlation
// children, not assembly input; mixed or partial ranges remain errors.
func (f *ParentFinalizer) FinalizeFromChildren(ctx context.Context, parentID string) (bool, queue.Artifact, error) {
	children, err := f.queue.Children(ctx, parentID)
	if err != nil {
		return false, queue.Artifact{}, err
	}
	start, end, ok := childFrameRange(children)
	if !ok {
		if len(children) == 0 || allChildrenUnranged(children) {
			// ParentJobID also correlates ordinary render jobs with a PipelineGen
			// run. Those families are published by their submitter and are not
			// packet-copy chunk assemblies. Treat them as not-applicable instead
			// of claiming the parent and logging a false "no frame range" error.
			return false, queue.Artifact{}, nil
		}
		return false, queue.Artifact{}, fmt.Errorf("parent finalizer: child family of %s has no complete frame range to assemble", parentID)
	}
	return f.finalize(ctx, parentID, start, end, children)
}

func allChildrenUnranged(children []*queue.Job) bool {
	if len(children) == 0 {
		return true
	}
	for _, child := range children {
		if child == nil || child.FrameRange != nil {
			return false
		}
	}
	return true
}

// childFrameRange returns the half-open [start, end) frame range a child family
// spans, or false when the family is empty or a boundary child carries no frame
// range. It deliberately takes the family as an argument: the range is only
// meaningful relative to the read it came from.
func childFrameRange(children []*queue.Job) (int64, int64, bool) {
	if len(children) == 0 {
		return 0, 0, false
	}
	first, last := children[0], children[len(children)-1]
	if first == nil || last == nil || first.FrameRange == nil || last.FrameRange == nil {
		return 0, 0, false
	}
	return first.FrameRange.Start, last.FrameRange.End, true
}

// finalize runs the finalization protocol against an already-read pre-claim
// child family, so the caller never pays for the same read twice.
func (f *ParentFinalizer) finalize(ctx context.Context, parentID string, start, end int64, children []*queue.Job) (bool, queue.Artifact, error) {
	// Fail before the claim, not after assembly: a finalizer without an object
	// store cannot persist the parent, and claiming the family would only make
	// a configuration error look like a lease/retry problem.
	if f.store == nil {
		return false, queue.Artifact{}, fmt.Errorf("parent finalizer: object store is required to assemble a chunk family")
	}
	claimedJob, claimed, children, err := f.claimParentFinalization(ctx, parentID, start, end, children)
	if err != nil || !claimed {
		return false, queue.Artifact{}, err
	}
	workCtx, stopLease := f.startParentLeaseRenewal(ctx, parentID, claimedJob)
	defer stopLease()
	if err := f.prepareParentOutput(); err != nil {
		return false, queue.Artifact{}, err
	}
	// The anchor plan is compiled ONCE: it owns both the audio mux request and
	// the frame count the probe is allowed to reuse.
	audio, err := anchorAudioSource(claimedJob)
	if err != nil {
		return false, queue.Artifact{}, err
	}
	// A re-claimed parent whose artifact is already durable must never be
	// assembled again: the bytes survived the failed publication/complete
	// report, so resume at delivery. This is the parent counterpart of the
	// segment publication-only retry.
	if artifact, ok := durableParentArtifact(claimedJob); ok {
		return f.finalizeExisting(workCtx, parentID, claimedJob, artifact, audio.canvasFrames)
	}
	inputs, err := f.parentInputPaths(workCtx, children)
	if err != nil {
		return false, queue.Artifact{}, err
	}
	output := filepath.Join(f.outputDir, parentID+".mp4")
	// The assembled parent is a temporary staging file: it is uploaded below
	// and must never accumulate on the worker. A failed removal is logged.
	defer func() {
		if err := os.Remove(output); err != nil && !os.IsNotExist(err) {
			log.Printf("parent %s: remove staging output %s: %v", parentID, output, err)
		}
	}()
	assembleReq, err := f.parentAssembleRequest(workCtx, parentID, output, children, claimedJob, inputs, audio)
	if err != nil {
		return false, queue.Artifact{}, err
	}
	if err := f.assembler.Assemble(workCtx, assembleReq); err != nil {
		return false, queue.Artifact{}, err
	}
	artifact, err := f.persistAndPublishParent(workCtx, parentID, claimedJob, output, audio.canvasFrames)
	if err != nil {
		// Keep the persisted artifact attached to the error: the bytes are
		// durable, and the caller needs them to record a publication-only retry
		// instead of paying for another assembly.
		f.recordParentRetry(workCtx, parentID, claimedJob, artifact, err)
		return false, artifact, err
	}
	return f.completeFinalizedParent(workCtx, parentID, claimedJob, artifact)
}

func (f *ParentFinalizer) completeFinalizedParent(ctx context.Context, parentID string, claimedJob *queue.Job, artifact queue.Artifact) (bool, queue.Artifact, error) {
	if err := ctx.Err(); err != nil {
		return false, artifact, err
	}
	if err := f.queue.Complete(ctx, parentID, claimedJob.LeaseGeneration, artifact); err != nil {
		// The publish may have succeeded; keep the Drive identity on the
		// rendered artifact so the retry only re-reports completion.
		f.recordParentRetry(ctx, parentID, claimedJob, artifact, err)
		return false, artifact, err
	}
	return true, artifact, nil
}

// durableParentArtifact returns the artifact a re-claimed parent already owns.
// A non-empty storage key is the single durability predicate, shared with the
// segment report path (hasDurableArtifact).
func durableParentArtifact(job *queue.Job) (queue.Artifact, bool) {
	if job == nil || job.Artifact == nil || job.Artifact.StorageKey == "" {
		return queue.Artifact{}, false
	}
	return *job.Artifact, true
}

// finalizeExisting completes a re-claimed parent from its durable artifact. It
// republishes only when the previous attempt did not already produce a Drive
// identity, then reports completion. No child input is read and no assembly is
// run.
func (f *ParentFinalizer) finalizeExisting(ctx context.Context, parentID string, claimedJob *queue.Job, artifact queue.Artifact, knownFrameCount int) (bool, queue.Artifact, error) {
	// A durable artifact recorded by a failed probe carries no structural
	// facts. Complete would reject it, so certify it now from the stored bytes
	// instead of re-assembling the family.
	if artifact.FrameCount == 0 || artifact.DurationUS == 0 {
		facts, err := f.probeStoredParent(ctx, artifact.StorageKey, knownFrameCount)
		if err != nil {
			f.recordParentRetry(ctx, parentID, claimedJob, artifact, err)
			return false, artifact, err
		}
		applyParentProbeFacts(&artifact, facts)
	}
	if artifact.DriveFileID == "" {
		published, err := f.publishParent(ctx, parentID, claimedJob, artifact)
		if err != nil {
			f.recordParentRetry(ctx, parentID, claimedJob, artifact, err)
			return false, artifact, err
		}
		artifact = published
	}
	if err := ctx.Err(); err != nil {
		return false, artifact, err
	}
	if err := f.queue.Complete(ctx, parentID, claimedJob.LeaseGeneration, artifact); err != nil {
		f.recordParentRetry(ctx, parentID, claimedJob, artifact, err)
		return false, artifact, err
	}
	return true, artifact, nil
}

// recordParentRetry records how a parent survives a failed publication or
// terminal report. A durable artifact becomes RENDERED (publication-only
// retry); a permanent configuration error becomes terminal; a failure with no
// durable bytes never happened, so the lease is left to expire. A failure of
// the report itself is logged, never allowed to mask the original cause.
func (f *ParentFinalizer) recordParentRetry(ctx context.Context, parentID string, claimedJob *queue.Job, artifact queue.Artifact, cause error) {
	if claimedJob == nil {
		return
	}
	if errors.Is(cause, ErrDrivePublicationPermanent) {
		if err := f.queue.FailPermanently(ctx, parentID, claimedJob.LeaseGeneration, cause.Error()); err != nil {
			log.Printf("parent %s: record permanent failure: %v", parentID, err)
		}
		return
	}
	if artifact.StorageKey == "" {
		return
	}
	if err := f.queue.Rendered(ctx, parentID, claimedJob.LeaseGeneration, cause.Error(), artifact); err != nil {
		log.Printf("parent %s: record publication-only retry: %v", parentID, err)
	}
}

// claimParentFinalization validates the pre-claim family, acquires the atomic
// finalization lease and re-validates the family the claim exposed.
func (f *ParentFinalizer) claimParentFinalization(ctx context.Context, parentID string, start, end int64, children []*queue.Job) (*queue.Job, bool, []*queue.Job, error) {
	if err := queue.ValidateChildren(children, start, end); err != nil {
		return nil, false, nil, err
	}
	claimedJob, claimed, err := f.queue.ClaimFinalization(ctx, parentID)
	if err != nil || !claimed {
		return nil, false, nil, err
	}
	children, err = f.queue.Children(ctx, parentID)
	if err != nil {
		return nil, false, nil, err
	}
	if err := queue.ValidateChildren(children, start, end); err != nil {
		return nil, false, nil, err
	}
	return claimedJob, true, children, nil
}

// startParentLeaseRenewal renews the parent lease until the caller stops it.
// The cleanup always cancels the work context and waits for the renewer.
func (f *ParentFinalizer) startParentLeaseRenewal(ctx context.Context, parentID string, claimedJob *queue.Job) (context.Context, func()) {
	workCtx, cancel := context.WithCancel(ctx)
	if claimedJob == nil || claimedJob.Lease <= 0 {
		return workCtx, cancel
	}
	interval := claimedJob.Lease / 2
	if interval <= 0 {
		interval = time.Second
	}
	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if leaserenew.RenewWithRetry(workCtx, f.queue, parentID, claimedJob.LeaseGeneration, interval, leaserenew.Policy{
					Attempts: f.leaseRenewAttempts,
					Backoff:  f.leaseRenewBackoff,
				}) {
					continue
				}
				log.Printf("parent %s: lease renew failed permanently, aborting finalization", parentID)
				cancel()
				return
			}
		}
	}()
	return workCtx, func() {
		cancel()
		<-renewDone
	}
}

// prepareParentOutput validates the finalizer dependencies and creates the
// staging directory.
func (f *ParentFinalizer) prepareParentOutput() error {
	if f.assembler == nil {
		return fmt.Errorf("parent finalizer: assembler is required")
	}
	if f.outputDir == "" {
		return fmt.Errorf("parent finalizer: output directory is required")
	}
	return os.MkdirAll(f.outputDir, 0o755)
}

// parentInputFetchConcurrency bounds the independent local-path resolutions
// of a chunk family. A serial loop paid one L3 fetch per chunk after the
// children had already been uploaded; the paths are independent and their
// order is preserved by the indexed result slice.
const parentInputFetchConcurrency = 4

// parentInputPaths materialises every verified child artifact in queue order.
func (f *ParentFinalizer) parentInputPaths(ctx context.Context, children []*queue.Job) ([]string, error) {
	inputs := make([]string, len(children))
	errs := make([]error, len(children))
	forEachBounded(len(children), parentInputFetchConcurrency, func(index int) {
		child := children[index]
		path, _, err := f.store.LocalPath(ctx, child.Artifact.StorageKey)
		if err != nil {
			errs[index] = fmt.Errorf("chunk %d local path: %w", child.ChunkIndex, err)
			return
		}
		inputs[index] = path
	})
	for index, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("chunk %d of %d: %w", index, len(children), err)
		}
	}
	return inputs, nil
}

// parentAssembleRequest builds the fragmented/audio-aware assembly request.
func (f *ParentFinalizer) parentAssembleRequest(ctx context.Context, parentID, output string, children []*queue.Job, claimedJob *queue.Job, inputs []string, audio anchorAudio) (chronon.AssembleRequest, error) {
	fragmented := true
	for _, child := range children {
		if child.Artifact.AudioStreams > 0 {
			fragmented = false
			break
		}
	}
	assembleReq := chronon.AssembleRequest{Inputs: inputs, Output: output, FragmentedMP4: fragmented}
	if audio.want {
		if f.store == nil {
			return chronon.AssembleRequest{}, fmt.Errorf("parent finalizer: anchor declares source audio but no store is wired to materialise it")
		}
		audioPath, _, err := f.store.LocalPath(ctx, audio.sourceHash)
		if err != nil {
			return chronon.AssembleRequest{}, fmt.Errorf("parent finalizer: anchor audio source: %w", err)
		}
		assembleReq.AudioSourcePath = audioPath
		assembleReq.AudioTargetSampleRate = audio.targetSampleRate
		// An audio-bearing parent keeps the classic MP4 whatever the children
		// report: the moov backpatch happens here, and the tail-upload lane
		// must never stream a file whose header is still open.
		assembleReq.FragmentedMP4 = false
	}
	return assembleReq, nil
}

// persistAndPublishParent stores the assembled artifact, certifies its video
// facts and publishes it through the same verified path as a segment artifact.
//
// The probe is mandatory: the queue's completion gate rejects a video artifact
// with no frame count or duration, and a parent without structural facts would
// either be recorded as unusable output or rejected after the assembly work was
// already paid for. Probing here makes the parent carry the same certified
// facts as a rendered segment.
func (f *ParentFinalizer) persistAndPublishParent(ctx context.Context, parentID string, claimedJob *queue.Job, output string, knownFrameCount int) (queue.Artifact, error) {
	artifact, err := persistParentArtifact(ctx, f.store, parentID, output)
	if err != nil {
		return queue.Artifact{}, err
	}
	facts, err := f.probeParent(ctx, output, knownFrameCount)
	if err != nil {
		// The bytes are durable even though their certification failed. Return
		// the artifact so the caller records a publication-only retry instead
		// of letting the lease expire and paying for another assembly.
		return artifact, fmt.Errorf("parent finalizer: probe assembled parent: %w", err)
	}
	applyParentProbeFacts(&artifact, facts)
	return f.publishParent(ctx, parentID, claimedJob, artifact)
}

// probeParent runs the structural probe under a bounded budget. The budget is
// the difference between a classified PROBE_TIMEOUT and a worker that is
// SIGKILLed mid-probe: the artifact is already durable at this point, so the
// failure must describe the host, never the bytes.
func (f *ParentFinalizer) probeParent(ctx context.Context, output string, knownFrameCount int) (media.ProbeResult, error) {
	if f.probeFile == nil {
		return media.ProbeResult{}, fmt.Errorf("parent finalizer: media probe is required to certify the assembled parent")
	}
	probeCtx, cancel := context.WithTimeout(ctx, parentProbeBudget)
	defer cancel()
	return f.probeFile(probeCtx, output, knownFrameCount)
}

// probeStoredParent certifies a durable artifact that a failed probe left
// without facts. The bytes are read from the object store, so a resume never
// re-assembles the family.
func (f *ParentFinalizer) probeStoredParent(ctx context.Context, storageKey string, knownFrameCount int) (media.ProbeResult, error) {
	if f.store == nil {
		return media.ProbeResult{}, fmt.Errorf("parent finalizer: object store is required to re-probe a durable parent")
	}
	path, _, err := f.store.LocalPath(ctx, storageKey)
	if err != nil {
		return media.ProbeResult{}, fmt.Errorf("parent finalizer: local path for durable parent %q: %w", storageKey, err)
	}
	return f.probeParent(ctx, path, knownFrameCount)
}

// publishParent applies the SAME canonical policy as a rendered segment. The
// configured publisher is a capability, never intent: a store-only parent stays
// store-only even when this worker holds Drive credentials, and a parent that
// explicitly asks for Drive without the capability fails permanently instead of
// being silently skipped.
func (f *ParentFinalizer) publishParent(ctx context.Context, parentID string, claimedJob *queue.Job, artifact queue.Artifact) (queue.Artifact, error) {
	if artifact.Metrics == nil {
		artifact.Metrics = map[string]float64{}
	}
	policy := PublicationObjectStoreOnly
	if claimedJob != nil {
		policy = ResolvePublicationPolicy(claimedJob.PublicationPolicy)
	}
	if policy != PublicationObjectStoreAndDrive {
		artifact.Metrics[metricnames.PublicationDriveSkippedPolicy] = 1
		return artifact, nil
	}
	if f.publisher == nil {
		artifact.Metrics[metricnames.PublicationDriveSkippedCapability] = 1
		return artifact, ErrDrivePublicationPermanent
	}
	published, err := publishAndVerify(ctx, f.store, f.publisher, parentID+".mp4", artifact)
	if err != nil {
		return artifact, err
	}
	artifact.DriveFileID, artifact.DriveLink = published.FileID, published.WebViewLink
	return artifact, nil
}

// applyParentProbeFacts projects the probe onto the artifact. These are the
// same certified facts newStoredArtifact records for a rendered segment, so a
// consumer inspects the parent and the segment identically.
func applyParentProbeFacts(artifact *queue.Artifact, probe media.ProbeResult) {
	if artifact == nil {
		return
	}
	artifact.Container = probe.Container
	artifact.PixelFormat = probe.PixelFormat
	artifact.AudioStreams = probe.AudioStreams
	artifact.Codec = probe.VideoCodec
	artifact.CodecProfile = probe.CodecProfile
	artifact.Width, artifact.Height = probe.Width, probe.Height
	artifact.FPSNum, artifact.FPSDen = probe.FPSNum, probe.FPSDen
	artifact.FrameCount = probe.FrameCount
	artifact.DurationUS = probe.DurationUS
	artifact.FirstFrameKeyframe = probe.FirstFrameKeyframe
	artifact.ClosedGOP = probe.ClosedGOP
	artifact.OutputFacts = outputFactsFromProbe(&probe)
}

// anchorAudio is the family anchor's single source-audio mux request, derived
// from the anchor's semantic plan document — the FULL mapping the producer
// submits for the anchor (children carry the video-only mapping).
type anchorAudio struct {
	sourceHash       string
	targetSampleRate int
	// canvasFrames is the plan's certified duration. The parent probe reuses
	// it so a fragmented MP4 without nb_frames never triggers a full
	// -count_frames decode of the assembled artifact.
	canvasFrames int
	want         bool
}

// anchorAudioSource is the SINGLE typed authority for the finalizer's audio
// mux. It reads the anchor plan through overlay.CompileSemantic — the same
// compiler the render path uses — so the audio policy (Plan.Output.Audio) and
// the source asset (the layer with id "source", matched against the compile's
// content-addressed asset list) are interpreted exactly once and exactly the
// way a single-job render interprets them.
//
// Fail-closed: an undecodable plan, an audio declaration with no source
// layer, or a source layer whose asset is missing from the compile is an
// error — never a silently silent parent that would break the clip artifact
// contract. A plan that declares NO audio legitimately returns want=false:
// the family stays silent and fragmented.
func anchorAudioSource(job *queue.Job) (anchorAudio, error) {
	if job == nil || len(job.RenderPlan) == 0 {
		return anchorAudio{}, nil
	}
	result, err := overlay.CompileSemantic(job.RenderPlan)
	if err != nil {
		return anchorAudio{}, fmt.Errorf("parent finalizer: compile anchor plan: %w", err)
	}
	audio := anchorAudio{}
	if result.Plan != nil {
		audio.canvasFrames = int(result.Plan.Canvas.DurationFrames)
	}
	if external, ok := externalAudioAnchor(result.Plan, audio.canvasFrames); ok {
		return external, nil
	}
	if result.Plan == nil || result.Plan.Output.Audio == nil || result.Plan.Output.Audio.Mode == "" {
		return audio, nil
	}
	return sourceAudioAnchor(result.Plan, result.Assets, audio.canvasFrames)
}

func externalAudioAnchor(plan *overlay.Plan, canvasFrames int) (anchorAudio, bool) {
	if plan == nil || plan.Output.Audio == nil || plan.Output.Audio.ExternalAudioSHA256 == "" {
		return anchorAudio{}, false
	}
	return anchorAudio{
		sourceHash:       plan.Output.Audio.ExternalAudioSHA256,
		targetSampleRate: plan.Output.Audio.SampleRate,
		canvasFrames:     canvasFrames,
		want:             true,
	}, true
}

func sourceAudioAnchor(plan *overlay.Plan, assets []overlay.Asset, canvasFrames int) (anchorAudio, error) {
	for _, layer := range plan.Layers {
		if layer.ID != "source" || layer.Source == "" {
			continue
		}
		for _, asset := range assets {
			if asset.LogicalPath == layer.Source {
				return anchorAudio{
					sourceHash:       asset.Hash,
					targetSampleRate: plan.Output.Audio.SampleRate,
					canvasFrames:     canvasFrames,
					want:             true,
				}, nil
			}
		}
		return anchorAudio{}, fmt.Errorf("parent finalizer: anchor declares source audio but source asset %q is not in the compile asset set", layer.Source)
	}
	return anchorAudio{}, fmt.Errorf("parent finalizer: anchor declares source audio but the plan has no source layer to mux from")
}
