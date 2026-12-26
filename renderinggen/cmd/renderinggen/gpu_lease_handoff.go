package main

import (
	"context"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/config"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/processor"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// runGPUWithLease adopts the lease session created by the prep pool. The
// session keeps renewing across the admission queue, so the GPU lane must not
// open a second renewal loop; it only attaches the liveness heartbeat and
// stops the session when the render ends.
func runGPUWithLease(ctx context.Context, q *queue.Client, proc *processor.Processor, p *preppedJob, timings config.PipelineConfig) error {
	run := func(jobCtx context.Context) error {
		// The native Vulkan renderer emits no frame milestones, so the queue
		// would see silence from admission until the artifact lands. Keep a
		// liveness tick for the whole render; the IPC watchdog still owns the
		// real stall decision.
		heartbeatCtx, stop := context.WithCancel(jobCtx)
		defer stop()
		go runRenderLivenessHeartbeat(heartbeatCtx, q, p.job.ID, p.job.LeaseGeneration, gpuLaneWaitHeartbeatInterval,
			func() (int64, int64) {
				if snap := proc.ProgressSnapshot(p.job.ID); snap != nil {
					return snap.FramesDone, snap.FramesTotal
				}
				return 0, 0
			})
		return proc.RunGPU(jobCtx, p.prepared)
	}
	if p.lease != nil {
		err := run(p.lease.Context())
		p.lease.Stop()
		return err
	}
	return withLeaseVoid(ctx, p.job, q, timings, run)
}
