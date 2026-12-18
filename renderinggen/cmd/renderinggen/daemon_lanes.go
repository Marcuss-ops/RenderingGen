// daemon_lanes.go — worker-side wiring of the per-daemon lane attestation
// (ticket RenderingGen #2).
//
// The worker advertises capacity and capabilities ONLY for the daemon lanes
// that answered the IPC capability handshake with a healthy, Release,
// same-build (as the deployed CLI snapshot) declaration. The lane policy from
// config decides whether a bad lane stops startup (fail_closed) or is withdrawn
// from capacity (healthy_only); it never silently keeps the configured slot
// count.
package main

import (
	"context"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/config"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workermetrics"
)

// laneAttestation holds the last per-socket attestation for /health. The probe
// goroutine writes it, HTTP handlers read it, so it carries its own lock
// instead of sharing the renderer's atomics.
type laneAttestation struct {
	mu       sync.RWMutex
	statuses []chronon.DaemonLaneStatus
	healthy  int
}

func (a *laneAttestation) set(statuses []chronon.DaemonLaneStatus, healthy int) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.statuses = append(a.statuses[:0], statuses...)
	a.healthy = healthy
}

func (a *laneAttestation) snapshot() ([]chronon.DaemonLaneStatus, int) {
	if a == nil {
		return nil, 0
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]chronon.DaemonLaneStatus(nil), a.statuses...), a.healthy
}

// daemonLaneSetup is the result of the startup attestation and the owner of the
// periodic re-probe.
type daemonLaneSetup struct {
	renderer        chronon.Renderer
	controller      chronon.LaneHealthController
	attestation     *laneAttestation
	anchorSocket    string
	capabilities    []string
	providesGPULane bool
	gpuLanes        int
	sockets         []string
	requestedLanes  int
	opts            chronon.LaneProbeOptions
	interval        time.Duration
}

// laneRequirements maps the worker's config to the capability requirements a
// daemon declaration must satisfy. Only the strict native hot path demands
// compiled GPU features; every lane always requires the handshake, ready
// verdict, Release build and a build SHA matching the deployed snapshot.
func laneRequirements(cfg *config.Config) chronon.Requirements {
	if cfg.Chronon.StrictNative() {
		return chronon.GPUHotPathRequirements()
	}
	return chronon.Requirements{}
}

// setupDaemonLanes attests every configured daemon socket and builds the
// health-aware spread renderer over them.
//
// The spread always contains ALL configured sockets so a lane that recovers
// later can be re-admitted by the monitor; the initially unhealthy ones are
// marked out of routing, and the advertised lane count is the one the healthy
// lanes prove.
func setupDaemonLanes(ctx context.Context, cfg *config.Config, cliSnapshot *chronon.Capabilities) (*daemonLaneSetup, error) {
	policy, err := chronon.ParseDaemonLanePolicy(cfg.Chronon.LanePolicy)
	if err != nil {
		return nil, err
	}
	sockets := cfg.Chronon.RenderSockets()
	opts := chronon.LaneProbeOptions{
		Policy:           policy,
		Requirements:     laneRequirements(cfg),
		ExpectedBuildSHA: strings.TrimSpace(cliSnapshot.BuildSHA),
		AllowNonRelease:  os.Getenv("RENDERINGGEN_ALLOW_DEBUG_CHRONON") == "1",
		ProbeTimeout:     probeTimeout(cfg),
	}
	report, err := chronon.VerifyDaemonLanes(ctx, sockets, cfg.Worker.GPULanes, opts)
	if err != nil {
		return nil, err
	}
	spread, err := chronon.SpreadAcrossSocketsWithStallTimeout(sockets, cfg.Worker.GPULanes, cfg.Chronon.StallTimeout)
	if err != nil {
		return nil, err
	}
	controller, ok := spread.(chronon.LaneHealthController)
	if !ok {
		return nil, errLanesControllerMissing
	}
	setup := &daemonLaneSetup{
		renderer:        spread,
		controller:      controller,
		attestation:     &laneAttestation{},
		anchorSocket:    report.HealthySockets[0],
		capabilities:    report.Capabilities,
		providesGPULane: report.ProvidesGPULane,
		gpuLanes:        report.EffectiveLanes,
		sockets:         sockets,
		requestedLanes:  cfg.Worker.GPULanes,
		opts:            opts,
		interval:        laneProbeInterval(cfg),
	}
	setup.applyReport(report)
	setup.logReport("startup", report)
	return setup, nil
}

type laneControllerMissingError struct{}

func (laneControllerMissingError) Error() string {
	return "chronon socket spread does not expose health-aware lane routing"
}

var errLanesControllerMissing error = laneControllerMissingError{}

// laneProbeInterval resolves the re-probe cadence: an unset interval uses the
// package default so a zero value never disables the monitor.
func laneProbeInterval(cfg *config.Config) time.Duration {
	if cfg.Chronon.LaneProbeInterval > 0 {
		return cfg.Chronon.LaneProbeInterval
	}
	return chronon.DefaultLaneProbeInterval
}

// probeTimeout bounds one lane probe: the configured stall timeout is the
// natural upper bound for "the daemon did not answer", capped at the lane
// probe default so a 3-minute render stall budget does not turn startup
// attestation into a 3-minute wait per dead socket.
func probeTimeout(cfg *config.Config) time.Duration {
	timeout := chronon.DefaultLaneProbeTimeout
	if cfg.Chronon.StallTimeout > 0 && cfg.Chronon.StallTimeout < timeout {
		timeout = cfg.Chronon.StallTimeout
	}
	return timeout
}

// applyReport pushes a fresh attestation into routing and the /health view.
func (s *daemonLaneSetup) applyReport(report *chronon.LaneProbeReport) {
	if s == nil || report == nil {
		return
	}
	for i, lane := range report.Lanes {
		s.controller.SetLaneHealthy(i, lane.Healthy)
	}
	s.attestation.set(report.Lanes, len(report.HealthySockets))
}

func (s *daemonLaneSetup) logReport(phase string, report *chronon.LaneProbeReport) {
	if s == nil || report == nil {
		return
	}
	for _, lane := range report.Lanes {
		if lane.Healthy {
			log.Printf("daemon lane %s healthy: phase=%s declaration=%s protocol=v%d pid=%d build_sha=%s build_type=%s active_jobs=%d caps=%d",
				lane.Socket, phase, lane.Declaration, lane.ProtocolVersion, lane.PID,
				lane.BuildSHA, lane.BuildType, lane.ActiveJobs, len(lane.StaticCapabilities))
			continue
		}
		log.Printf("WARN daemon lane %s UNAVAILABLE: phase=%s reason=%q", lane.Socket, phase, lane.Reason)
	}
	log.Printf("daemon lane attestation %s: policy=%s requested_lanes=%d healthy_sockets=%d effective_lanes=%d gpu_lane=%t",
		phase, report.Policy, report.RequestedLanes, len(report.HealthySockets), report.EffectiveLanes, report.ProvidesGPULane)
}

// liveLanes returns the last attestation and healthy-lane count for /health.
func (s *daemonLaneSetup) liveLanes() ([]chronon.DaemonLaneStatus, int) {
	if s == nil {
		return nil, 0
	}
	return s.attestation.snapshot()
}

// startMonitor runs the periodic re-attestation until ctx is cancelled. Each
// probe is bounded and independent: a hung socket is withdrawn, and a lane that
// recovers is re-admitted to routing (capacity stays the startup-proven value,
// so recovery can never over-admit GPU work).
func (s *daemonLaneSetup) startMonitor(ctx context.Context, metrics *workermetrics.Metrics) {
	if s == nil || s.interval <= 0 {
		return
	}
	s.publishCapacity(metrics, len(s.sockets))
	go func() {
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.reprobe(ctx, metrics)
			}
		}
	}()
}

func (s *daemonLaneSetup) reprobe(ctx context.Context, metrics *workermetrics.Metrics) {
	probeCtx, cancel := context.WithTimeout(ctx, s.opts.ProbeTimeout)
	report, err := chronon.VerifyDaemonLanes(probeCtx, s.sockets, s.requestedLanes, s.opts)
	cancel()
	if report == nil {
		log.Printf("WARN daemon lane re-probe failed: %v", err)
		return
	}
	s.applyReport(report)
	s.publishCapacity(metrics, len(s.sockets))
	if err != nil {
		log.Printf("WARN daemon lanes degraded: %v", err)
	}
}

func (s *daemonLaneSetup) publishCapacity(metrics *workermetrics.Metrics, configured int) {
	_, healthy := s.liveLanes()
	metrics.SetLaneCapacity(healthy, configured, s.gpuLanes)
}
