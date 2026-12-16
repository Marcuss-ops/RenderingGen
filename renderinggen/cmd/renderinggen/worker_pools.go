// worker_pools.go owns the three-stage claim pipeline of the worker: CPU
// preparation feeds the GPU lanes, and CPU post-processing (probe, hash,
// store, publish) drains behind them. main() only wires the pools together.
package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/config"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/processor"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workerlog"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workermetrics"
)

// gpuLaneWaitHeartbeatInterval is how often a job reports liveness to the
// queue while it waits for a free GPU lane and while it renders. It must stay
// well below the producer watchdog window (180 s) so neither an admission wait
// nor a renderer without frame milestones can age into a false stall.
const gpuLaneWaitHeartbeatInterval = 30 * time.Second

// laneStateBeatInterval is how often the lane's open state interval is folded
// into its counter, so a scrape of an idle or long-rendering lane sees the time
// it has already spent in that state rather than only the finished intervals.
const laneStateBeatInterval = 15 * time.Second

// livenessQueue is the queue surface the render heartbeat needs. A tick is a
// liveness timestamp even when the frame values are unchanged; the IPC
// watchdog remains the authority on whether a render is actually stalled.
type livenessQueue interface {
	ReportProgress(ctx context.Context, id string, generation int64, framesDone, framesTotal int64) error
}

// runRenderLivenessHeartbeat reports the job's latest known frame position
// every interval until ctx ends. It never invents frames: with no tracker
// snapshot it reports 0/0, which the queue stores as a fresh liveness
// timestamp. Reporting the snapshot (when present) keeps a renderer that does
// emit frame lines from being reset to 0/0 by the liveness tick.
func runRenderLivenessHeartbeat(ctx context.Context, q livenessQueue, jobID string, generation int64, interval time.Duration, snapshot func() (int64, int64)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			done, total := int64(0), int64(0)
			if snapshot != nil {
				done, total = snapshot()
			}
			if err := q.ReportProgress(ctx, jobID, generation, done, total); err != nil {
				workerlog.ByJobID(jobID).Warnf("render liveness heartbeat: %v", err)
			}
		}
	}
}

// closeJobLog seals a finished job's per-job log files (and drops the job's log
// binding). A failure to close a diagnostic file is reported on the job's own
// record and never fails the job.
// leaseUntilText renders a lease deadline for the job log without pretending a
// zero time is a date.
func leaseUntilText(until time.Time) string {
	if until.IsZero() {
		return "-"
	}
	return until.UTC().Format(time.RFC3339)
}

func closeJobLog(jobLog *workerlog.Job, jobID string) {
	if err := workerlog.CloseJobLog(jobID); err != nil {
		jobLog.Warnf("close job log: %v", err)
	}
}

// cleanupPreparedWorkspace releases a workspace whose hand-off failed. The job
// is already failing, so cleanup cannot change the outcome, but a failed
// cleanup must be visible: the jobs root is frequently tmpfs and a systematic
// leak would otherwise be silent.
func cleanupPreparedWorkspace(prepared *processor.PreparedJob, jobID string) {
	if prepared == nil || prepared.Workspace == nil {
		return
	}
	if err := prepared.Workspace.Cleanup(); err != nil {
		log.Printf("worker: cleanup workspace for job %s: %v", jobID, err)
	}
}

// preppedJob is a claimed job whose CPU preparation succeeded; it is ready
// for the GPU lane. The workspace transfers ownership to the GPU lane.
type preppedJob struct {
	job             *queue.Job
	prepared        *processor.PreparedJob
	laneWaitStarted time.Time
}

// renderOutcome carries a GPU-completed job to the post pool.
type renderOutcome struct {
	job      *queue.Job
	prepared *processor.PreparedJob
	err      error
}

// runPrepPool claims jobs and runs their CPU-bound preparation. Prepare-only
// jobs complete here without touching the GPU lane. A rendered job observed
// by the prep pool (worker restart / stage hand-off) is forwarded straight to
// the post pool: its artifact is already durable and must never re-render.
func runPrepPool(ctx context.Context, q *queue.Client, proc *processor.Processor, admission *admissionQueue, timings config.PipelineConfig) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Long-poll claim: the server wakes this request as soon as a job may
		// be claimable (submit/rendered/fail/expiry). The claim accepts any
		// claimable state: pending render jobs AND rendered jobs awaiting a
		// publication-only retry (their durable artifact rides on the claim,
		// see job.Artifact below). The atomic claim remains unchanged (SKIP
		// LOCKED on the DB side), so the wait never assigns work, it only
		// removes the empty-queue sleep between renders.
		job, err := q.ClaimWait(ctx, timings.ClaimLongPoll)
		if err != nil {
			log.Printf("prep claim: %v", err)
			if !sleepCtx(ctx, timings.ClaimRetryDelay) {
				return
			}
			continue
		}
		if job == nil {
			continue
		}

		// Bind the job to the MASTER run id at the first moment the worker knows
		// it, and open the durable per-job log alongside the workspace: every
		// line from here on — including the claim/publication lines that precede
		// any workspace — carries job_id + parent_job_id, and the job's own log
		// file exists before the render does. Both are per-job state, so both
		// live in this simple claim-then-serve loop instead of a goroutine-local
		// map.
		jobLog := workerlog.BindJob(job.ParentJobID, job.ID)
		if path, logErr := proc.AttachDurableJobLog(job.ID); logErr != nil {
			jobLog.Warnf("durable job log unavailable: %v", logErr)
		} else {
			jobLog.Infof("job log: %s", path)
		}
		jobLog.Statef("claimed", "type=%s attempts=%d lease_generation=%d lease_until=%s chunk=%d parent=%s",
			job.JobType, job.Attempts, job.LeaseGeneration, leaseUntilText(job.LeaseUntil), job.ChunkIndex, job.ParentJobID)

		// Publication retry of a rendered job: never render again. The lease
		// is renewed for the whole upload so a multi-minute Drive publish can
		// never expire mid-transfer and be re-claimed by another worker.
		if job.Artifact != nil {
			jobLog.Statef("publishing", "artifact=%q policy=%s", job.Artifact.StorageKey, job.PublicationPolicy)
			jobLog.Infof("prep received durable artifact; switching to publication")
			artifact := *job.Artifact
			artifact.Metrics = nil
			pubErr := withLeaseVoid(ctx, job, q, timings, func(jobCtx context.Context) error {
				published, publishErr := proc.Publish(jobCtx, job.ID, job.PublicationPolicy, artifact)
				if publishErr != nil {
					return publishErr
				}
				// Complete while the lease is still held: a completion after
				// lease expiry would 409 and strand a finished artifact.
				return q.Complete(jobCtx, job.ID, job.LeaseGeneration, published)
			})
			if pubErr != nil {
				processor.ReportFailure(ctx, q, job, pubErr)
				closeJobLog(jobLog, job.ID)
				continue
			}
			jobLog.Infof("publication retry completed (artifact %q)", job.Artifact.StorageKey)
			closeJobLog(jobLog, job.ID)
			continue
		}

		// Producer imports take an explicit CPU-only path. They are never
		// prepared as semantic render plans and never enter a GPU lane.
		if job.JobType == queue.JobTypeOverlayImport {
			artifact, importErr := withLease(ctx, job, q, timings, func(jobCtx context.Context) (queue.Artifact, error) {
				return proc.ImportOverlayArtifact(jobCtx, job)
			})
			if importErr != nil {
				processor.ReportFailure(ctx, q, job, importErr)
				closeJobLog(jobLog, job.ID)
				continue
			}
			published, publishErr := withLease(ctx, job, q, timings, func(jobCtx context.Context) (queue.Artifact, error) {
				return proc.Publish(jobCtx, job.ID, job.PublicationPolicy, artifact)
			})
			if publishErr != nil {
				processor.ReportFailureWithArtifact(ctx, q, job.ID, job.LeaseGeneration, artifact, publishErr)
				closeJobLog(jobLog, job.ID)
				continue
			}
			processor.ReportComplete(ctx, q, job.ID, job.LeaseGeneration, published, true)
			closeJobLog(jobLog, job.ID)
			continue
		}

		// Prepare-only jobs finish here; they never occupy a GPU lane.
		if job.JobType == queue.JobTypeRenderPrepare {
			artifact, prepErr := withLease(ctx, job, q, timings, func(jobCtx context.Context) (queue.Artifact, error) {
				return proc.PrepareRenderPackage(jobCtx, job)
			})
			if prepErr != nil {
				processor.ReportFailure(ctx, q, job, prepErr)
				closeJobLog(jobLog, job.ID)
				continue
			}
			processor.ReportComplete(ctx, q, job.ID, job.LeaseGeneration, artifact, false)
			closeJobLog(jobLog, job.ID)
			continue
		}
		// The pre-timing overlay.prepare warm-up remains a separate path.
		if job.JobType == queue.JobTypeOverlayPrepare {
			artifact, prepErr := withLease(ctx, job, q, timings, func(jobCtx context.Context) (queue.Artifact, error) {
				return proc.Prepare(jobCtx, job)
			})
			if prepErr != nil {
				processor.ReportFailure(ctx, q, job, prepErr)
				closeJobLog(jobLog, job.ID)
				continue
			}
			processor.ReportComplete(ctx, q, job.ID, job.LeaseGeneration, artifact, false)
			closeJobLog(jobLog, job.ID)
			continue
		}

		// CPU preparation for a render job. Admission is owned by the lane
		// queue: acquire a preparation token BEFORE PrepareJob so a worker
		// never materializes a workspace the admission budget cannot hold.
		// The lease renewal must stay continuous from the token wait through
		// PrepareJob and the enqueue: a backlog that outlives the lease would
		// expire the claim and double-render the job. Wrap all three in one
		// withLeaseVoid so renewal never stops while the job waits.
		var prepared *processor.PreparedJob
		handoffErr := withLeaseVoid(ctx, job, q, timings, func(jobCtx context.Context) error {
			var err error
			prepared, err = handoffPrepared(jobCtx, q, job, admission, gpuLaneWaitHeartbeatInterval, func(ctx context.Context) (*processor.PreparedJob, error) {
				return proc.PrepareJob(ctx, job)
			})
			return err
		})
		if handoffErr != nil {
			if ctx.Err() != nil {
				if prepared != nil {
					cleanupPreparedWorkspace(prepared, job.ID)
				}
				closeJobLog(jobLog, job.ID)
				return
			}
			if errors.Is(handoffErr, context.Canceled) {
				// Lease permanently lost while waiting for GPU lane: the queue
				// has requeued the job elsewhere — do not ReportFailure (would
				// 409) and do not double-render. Workspace already cleaned on
				// jobCtx cancellation.
				closeJobLog(jobLog, job.ID)
				continue
			}
			processor.ReportFailure(ctx, q, job, handoffErr)
			closeJobLog(jobLog, job.ID)
			continue
		}
	}
}

// runAdmissionHeartbeat publishes the frames=0 liveness tick while a claimed
// job waits for admission. The native Vulkan renderer reports no frame
// milestones, so without this tick the queue would see silence from claim to
// first artifact and could age a perfectly healthy queued job into a stall.
func runAdmissionHeartbeat(ctx context.Context, q *queue.Client, job *queue.Job, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := q.ReportProgress(ctx, job.ID, job.LeaseGeneration, 0, 0); err != nil {
				workerlog.ByJobID(job.ID).Warnf("gpu lane wait heartbeat: %v", err)
			}
		}
	}
}

// handoffPrepared runs the admission-aware hand-off for one claimed render
// job: heartbeat, then a preparation token, then PrepareJob, then the enqueue.
//
// It MUST be called inside withLeaseVoid. Admission is not a stall — the job is
// claimed and RUNNING while it waits for a token or a queue slot — so the
// frames=0 heartbeat starts before the token wait, not only before the enqueue,
// and the lease is renewed across the whole interval. Without that, a full
// admission budget could outlive the lease, the queue would requeue the job and
// this worker would render a duplicate.
//
// The preparation token is returned on every failure path here. On success it
// is NOT returned: ownership passes to the GPU lane, which releases it after
// the render, because a job occupying the GPU still counts against the budget.
func handoffPrepared(ctx context.Context, q *queue.Client, job *queue.Job, admission *admissionQueue, heartbeatEvery time.Duration, prepare func(context.Context) (*processor.PreparedJob, error)) (*processor.PreparedJob, error) {
	heartbeatCtx, stopHeartbeat := context.WithCancel(ctx)
	defer stopHeartbeat()
	go runAdmissionHeartbeat(heartbeatCtx, q, job, heartbeatEvery)

	if err := admission.acquire(ctx); err != nil {
		return nil, err
	}
	tokenHeld := true
	defer func() {
		if tokenHeld {
			admission.release()
		}
	}()

	prepared, err := prepare(ctx)
	if err != nil {
		return nil, err
	}
	// The interval from here to the dequeue is this job's admission wait on the
	// GPU. The lane records it after dequeuing, before RunGPU starts writing the
	// job metrics; recording it here after the enqueue would race with the GPU
	// lane on PreparedJob.Metrics.
	if err := admission.enqueue(ctx, &preppedJob{job: job, prepared: prepared, laneWaitStarted: time.Now()}); err != nil {
		cleanupPreparedWorkspace(prepared, job.ID)
		return nil, err
	}
	tokenHeld = false
	return prepared, nil
}

// runGPULane is the only stage that invokes Chronon. One goroutine runs per
// configured GPU lane (cfg.Worker.GPULanes); the renderer itself is wrapped in
// chronon.LimitConcurrency(renderer, gpuLanes), so up to gpuLanes Chronon
// sessions — and therefore encoder sessions — run concurrently, matching the
// NVENC multi-session baseline. While Chronon works here, the prep pool
// prepares the next job and the post pool finalizes the previous one.
func runGPULane(ctx context.Context, q *queue.Client, proc *processor.Processor, admission *admissionQueue, doneCh chan<- renderOutcome, metrics *workermetrics.Metrics, timings config.PipelineConfig) {
	accounting := newLaneAccounting(time.Now, func(state string, d time.Duration) {
		metrics.ObserveLaneState(state, d)
	})
	// Export the time spent in the CURRENT state periodically: without this an
	// idle lane publishes no lane_state series at all, because the open
	// interval is only accounted when the state changes.
	stopBeat := startLaneStateBeat(accounting)
	defer func() {
		stopBeat()
		accounting.Flush()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		// The lane is idle while it waits for work and ready only when a
		// prepared job was already waiting. dequeue is immediate in the latter
		// case, so ready must stay near zero; a growing value means the
		// admission hand-off, not the arrival rate, is the bottleneck.
		if admission.len() > 0 {
			accounting.SetState(laneReady)
		} else {
			accounting.SetState(laneIdle)
		}
		p, err := admission.dequeue(ctx)
		if err != nil {
			return
		}
		accounting.SetState(laneRendering)
		{
			// Record before RunGPU touches the same per-job metrics map. This
			// ordering is required because the prep goroutine cannot safely
			// write the map after the enqueue has handed ownership to this
			// lane.
			var wait time.Duration
			if !p.laneWaitStarted.IsZero() {
				wait = time.Since(p.laneWaitStarted)
				processor.RecordGPULaneWait(p.prepared, wait)
				proc.ObserveLaneWait(wait)
			}
			workerlog.ByJobID(p.job.ID).Statef("waiting_gpu", "lane_wait_ms=%.1f", float64(wait.Microseconds())/1000)
			// Chronon is the long-running stage. Keep the queue lease alive
			// while it renders; renewing only during prepare/post would let a
			// normal software render expire and be claimed a second time.
			//
			// A running render may write nothing to its workspace for longer
			// than the stale-sweeper horizon (1h), so the workspace liveness
			// marker is refreshed here for the whole GPU stage: without it the
			// sweeper could RemoveAll a live render's directory.
			stopLeaseRefresh := startWorkspaceLeaseRefresh(p.prepared, p.job.ID, timings)
			gpuErr := withLeaseVoid(ctx, p.job, q, timings, func(jobCtx context.Context) error {
				// The native Vulkan renderer emits no frame milestones, so the
				// queue would otherwise see silence from admission until the
				// artifact lands and kill a healthy long render at 180 s. Keep a
				// liveness tick for the whole render, reporting the tracker's
				// real position when it has one. A genuinely stuck daemon is
				// still detected by the IPC watchdog's own progress window.
				heartbeatCtx, stopHeartbeat := context.WithCancel(jobCtx)
				defer stopHeartbeat()
				go runRenderLivenessHeartbeat(heartbeatCtx, q, p.job.ID, p.job.LeaseGeneration, gpuLaneWaitHeartbeatInterval,
					func() (int64, int64) {
						if snap := proc.ProgressSnapshot(p.job.ID); snap != nil {
							return snap.FramesDone, snap.FramesTotal
						}
						return 0, 0
					})
				return proc.RunGPU(jobCtx, p.prepared)
			})
			stopLeaseRefresh()
			// Duty-cycle telemetry: record this render's end so the next job's
			// gpu_gap_us metric measures the true dead time between renders.
			proc.PutGPURenderEnd(time.Now())
			// The render is over: return the admission token and account the
			// lane as idle while the post pool takes the artifact.
			admission.release()
			accounting.SetState(laneIdle)
			select {
			case doneCh <- renderOutcome{job: p.job, prepared: p.prepared, err: gpuErr}:
			case <-ctx.Done():
				return
			}
		}
	}
}

func startLaneStateBeat(accounting *laneAccounting) func() {
	beatDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(laneStateBeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-beatDone:
				return
			case <-ticker.C:
				accounting.Beat()
			}
		}
	}()
	return func() { close(beatDone) }
}

func startWorkspaceLeaseRefresh(prepared *processor.PreparedJob, jobID string, timings config.PipelineConfig) func() {
	renderDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(timings.WorkspaceLeaseRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-renderDone:
				return
			case <-ticker.C:
				if err := prepared.Workspace.WriteLease(time.Now().Add(timings.WorkspaceLeaseTTL)); err != nil {
					workerlog.ByJobID(jobID).Warnf("refresh workspace lease marker: %v", err)
				}
			}
		}
	}()
	return func() { close(renderDone) }
}

// runPostPool finalizes GPU-completed jobs (probe, hash, store, ledger) and
// publishes them. Workspace cleanup always runs here: it is the last owner.
func runPostPool(ctx context.Context, q *queue.Client, proc *processor.Processor, parentFinalizer *processor.ParentFinalizer, doneCh <-chan renderOutcome, timings config.PipelineConfig) {
	// Read once, from configuration: this pool and StagedRender (the other
	// workspace owner) must agree, and a second environment read is exactly how
	// they could diverge.
	keepWorkspaces := timings.KeepWorkspace
	for {
		select {
		case <-ctx.Done():
			return
		case out := <-doneCh:
			job, prepared := out.job, out.prepared
			jobLog := workerlog.ByJobID(job.ID)
			// The post pool is the last owner of the workspace, so cleanup runs
			// at the end of THIS iteration — never as a deferred call inside
			// the loop, which would postpone it until pool shutdown and let
			// every finished job's workspace accumulate (jobs root is often
			// /dev/shm, i.e. RAM).
			cleanup := func() {
				if keepWorkspaces {
					return
				}
				if err := prepared.Workspace.Cleanup(); err != nil {
					jobLog.Warnf("workspace cleanup: %v", err)
				}
			}
			if out.err != nil {
				processor.ReportFailure(ctx, q, job, out.err)
				cleanup()
				closeJobLog(jobLog, job.ID)
				continue
			}
			var artifact queue.Artifact
			err := withLeaseVoid(ctx, job, q, timings, func(jobCtx context.Context) error {
				var finalizeErr error
				artifact, finalizeErr = proc.FinalizeJob(jobCtx, prepared)
				if finalizeErr != nil {
					return finalizeErr
				}
				// Rendering stops as soon as the artifact is durable in object
				// storage; Drive publication is part of this pool, not the GPU
				// lane's critical path.
				artifact, finalizeErr = proc.Publish(jobCtx, job.ID, job.PublicationPolicy, artifact)
				return finalizeErr
			})
			if err != nil {
				// The render may have finished with the bytes durable in the
				// object store before a later stage (external publication)
				// failed. hasDurableArtifact decides the transition: Rendered
				// keeps such a job claimable for a publication-only retry;
				// anything else is a render failure.
				processor.ReportFailureWithArtifact(ctx, q, job.ID, job.LeaseGeneration, artifact, err)
				cleanup()
				closeJobLog(jobLog, job.ID)
				continue
			}
			jobLog.Infof("artifact: storage_key=%q sha256=%q size=%d copy_eligible=%t backend=%q frames=%d %dx%d",
				artifact.StorageKey, artifact.ArtifactHash, artifact.SizeBytes,
				artifact.CopyEligible, artifact.Backend, artifact.FrameCount, artifact.Width, artifact.Height)
			processor.ReportComplete(ctx, q, job.ID, job.LeaseGeneration, artifact, true)
			if parentFinalizer != nil && job.ParentJobID != "" {
				tryFinalizeParent(ctx, parentFinalizer, job.ParentJobID)
			}
			// Cleanup is intentionally after Complete/parent-finalize: the
			// queue is the durable record and parent assembly reads the
			// children's artifacts from the object store/L2, never from the
			// child workspace.
			cleanup()
			// Seal the per-job log LAST: everything this stage had to say is
			// already in it, and the durable copy under the jobs root (attached
			// at claim) survives the workspace cleanup above.
			closeJobLog(jobLog, job.ID)
		}
	}
}
