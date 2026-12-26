// Command renderinggen is the RenderingGen GPU worker.
//
// Startup sequence:
//
//	load config -> detect GPU -> verify Chronon -> connect queue -> READY -> claim jobs
//
// File layout: main.go only sequences the phases. Config load, renderers,
// pipeline construction, health/registration and the three-stage pools live in
// bootstrap.go (pool implementations in worker_pools.go, lease renewal in
// lease.go).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/buildinfo"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// workerRegistrar is the queue surface the shutdown path needs. Keeping it an
// interface makes the drain registration testable without a live queue.
type workerRegistrar interface {
	Register(context.Context, queue.Worker) error
}

// markWorkerDraining re-registers the worker with the draining lifecycle
// status. The whole registration is sent: the queue upsert overwrites every
// column, so a partial payload would erase the worker identity.
func markWorkerDraining(ctx context.Context, registrar workerRegistrar, registration queue.Worker) error {
	registration.Status = queue.WorkerStatusDraining
	return registrar.Register(ctx, registration)
}

// markWorkerDrainingOnSignal registers the draining status at the MOMENT the
// shutdown signal arrives, before the pools finish their in-flight renders.
// Doing it only after workers.Wait() leaves a window where the queue keeps
// handing new claims to a worker that is already stopping.
func markWorkerDrainingOnSignal(ctx context.Context, registrar workerRegistrar, registration queue.Worker) {
	go func() {
		<-ctx.Done()
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := markWorkerDraining(drainCtx, registrar, registration); err != nil {
			log.Printf("queue worker drain registration: %v", err)
			return
		}
		log.Printf("worker %s marked draining at signal (%v)", registration.ID, context.Cause(ctx))
	}()
}

func main() {
	configPath := flag.String("config", "/etc/renderinggen/config.yaml", "path to config file")
	flag.Parse()

	// Publish the process identity before anything can fail: /health then
	// answers "which binary, which commit, which config is this worker running?"
	// which previously required auditing the unit file, the `ps` line and the
	// config backups under /etc by hand.
	buildinfo.SetRuntime(buildinfo.RuntimeInfo{
		ConfigPath: *configPath,
		Mode:       "renderinggen-worker",
	})

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	ctx, cancelCause := context.WithCancelCause(context.Background())
	defer cancelCause(nil)
	invocationID := fmt.Sprintf("%d-%d", time.Now().UTC().UnixNano(), os.Getpid())
	go func() {
		select {
		case sig := <-signals:
			cancelCause(fmt.Errorf("signal %s", sig))
		case <-ctx.Done():
		}
	}()
	log.Printf("worker invocation %s started", invocationID)
	defer func() {
		log.Printf("worker invocation %s exit reason=%v", invocationID, context.Cause(ctx))
	}()

	cfg := loadWorkerConfig(ctx, *configPath)
	gpuInfo := detectGPU(cfg)
	renderers := buildRenderers(ctx, cfg)
	pipeline := buildWorkerPipeline(ctx, cfg, renderers)
	registration := startWorkerSurface(ctx, cfg, gpuInfo, renderers, pipeline)
	markWorkerDrainingOnSignal(ctx, pipeline.queue, registration)

	runWorkerPools(ctx, cfg, renderers, pipeline, registration)
}
