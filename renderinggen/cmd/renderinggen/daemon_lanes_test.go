package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/config"
)

// laneTestDaemon answers the CAPABILITIES handshake on a unix socket so the
// worker startup path can be exercised without real daemon processes.
type laneTestDaemon struct {
	socket string
	ln     net.Listener
	mu     sync.Mutex
	decl   chronon.DaemonDeclaration
	closed bool
}

func startLaneTestDaemon(t *testing.T, socket string, decl chronon.DaemonDeclaration) *laneTestDaemon {
	t.Helper()
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen %s: %v", socket, err)
	}
	d := &laneTestDaemon{socket: socket, ln: ln, decl: decl}
	go d.serve()
	t.Cleanup(d.close)
	return d
}

func (d *laneTestDaemon) serve() {
	for {
		conn, err := d.ln.Accept()
		if err != nil {
			return
		}
		go d.handle(conn)
	}
}

func (d *laneTestDaemon) handle(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, 12)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	cmd := binary.BigEndian.Uint32(header[4:8])
	plen := binary.BigEndian.Uint32(header[8:12])
	if plen > 0 {
		if _, err := io.ReadFull(conn, make([]byte, plen)); err != nil {
			return
		}
	}
	var status uint32
	var message string
	if cmd == 11 { // ipcCommandCapabilities
		d.mu.Lock()
		raw, err := json.Marshal(d.decl)
		d.mu.Unlock()
		if err != nil {
			status, message = 1, err.Error()
		} else {
			status, message = 0, string(raw)
		}
	} else {
		status, message = 3, "unexpected command in lane test"
	}
	frame := make([]byte, 12+len(message))
	binary.BigEndian.PutUint32(frame[0:4], 0x43484e33)
	binary.BigEndian.PutUint32(frame[4:8], status)
	binary.BigEndian.PutUint32(frame[8:12], uint32(len(message)))
	copy(frame[12:], message)
	_, _ = conn.Write(frame)
}

func (d *laneTestDaemon) close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	d.mu.Unlock()
	_ = d.ln.Close()
}

func laneTestDeclaration(sha, buildType string, effects ...string) chronon.DaemonDeclaration {
	gpuEffects := make([]chronon.GPUEffect, 0, len(effects))
	for _, id := range effects {
		gpuEffects = append(gpuEffects, chronon.GPUEffect{
			ID: "overlay.effect." + id, Route: "native_zero_readback",
			BackendEnabled: true, Supported: true,
		})
	}
	return chronon.DaemonDeclaration{
		Declaration:     "daemon_runtime",
		ProtocolVersion: 1,
		PID:             1000,
		ActiveJobs:      0,
		Ready:           true,
		Checks:          []chronon.DaemonCheck{{ID: "encoder.nvenc", Status: "pass"}},
		Capabilities: &chronon.Capabilities{
			Vulkan: true, CUDAInterop: true, DirectYUV: true,
			NativeFFmpeg: true, NVDEC: true, NVENC: true, IPC: true,
			BuildSHA: sha, BuildType: buildType, GPUEffects: gpuEffects,
		},
	}
}

func laneTestConfig(sockets []string, policy string) *config.Config {
	cfg := &config.Config{}
	cfg.Worker.GPULanes = len(sockets)
	cfg.Worker.ID = "test-worker"
	cfg.Chronon.Mode = "ipc"
	cfg.Chronon.SocketPaths = sockets
	cfg.Chronon.Backend = "vulkan"
	cfg.Chronon.LanePolicy = policy
	cfg.Chronon.LaneProbeInterval = time.Hour
	cfg.Chronon.StallTimeout = 2 * time.Second
	return cfg
}

func laneTestSnapshot(sha string) *chronon.Capabilities {
	return &chronon.Capabilities{BuildSHA: sha, BuildType: "Release", Vulkan: true}
}

func TestSetupDaemonLanesFailClosedRejectsUnhealthyLane(t *testing.T) {
	dir := t.TempDir()
	sockets := []string{
		filepath.Join(dir, "a.sock"),
		filepath.Join(dir, "b.sock"),
		filepath.Join(dir, "c.sock"),
	}
	startLaneTestDaemon(t, sockets[0], laneTestDeclaration("sha-a", "Release", "vignette"))
	startLaneTestDaemon(t, sockets[1], laneTestDeclaration("sha-a", "Debug", "vignette"))
	startLaneTestDaemon(t, sockets[2], laneTestDeclaration("sha-a", "Release", "vignette"))

	cfg := laneTestConfig(sockets, "fail_closed")
	_, err := setupDaemonLanes(context.Background(), cfg, laneTestSnapshot("sha-a"))
	if err == nil || !strings.Contains(err.Error(), "fail_closed") {
		t.Fatalf("fail_closed setup err = %v, want rejection naming the unhealthy lane", err)
	}
}

func TestSetupDaemonLanesHealthyOnlyPublishesProvenCapacity(t *testing.T) {
	dir := t.TempDir()
	sockets := []string{
		filepath.Join(dir, "a.sock"),
		filepath.Join(dir, "b.sock"),
		filepath.Join(dir, "c.sock"),
	}
	startLaneTestDaemon(t, sockets[0], laneTestDeclaration("sha-a", "Release", "vignette", "bloom"))
	startLaneTestDaemon(t, sockets[1], laneTestDeclaration("sha-a", "Release", "vignette"))
	// sockets[2] never listens: the lane is down.

	cfg := laneTestConfig(sockets, "healthy_only")
	setup, err := setupDaemonLanes(context.Background(), cfg, laneTestSnapshot("sha-a"))
	if err != nil {
		t.Fatalf("healthy_only setup: %v", err)
	}
	if setup.gpuLanes != 2 {
		t.Fatalf("gpuLanes = %d, want 2 (two healthy daemons out of three)", setup.gpuLanes)
	}
	if setup.anchorSocket != sockets[0] {
		t.Fatalf("anchor socket = %q, want first healthy %q", setup.anchorSocket, sockets[0])
	}
	if !setup.providesGPULane {
		t.Fatal("healthy Vulkan daemons must provide the GPU lane")
	}
	for _, capability := range setup.capabilities {
		if strings.Contains(capability, "bloom") {
			t.Fatalf("bloom is not declared by every healthy lane: %v", setup.capabilities)
		}
	}
	health := setup.controller.LaneHealth()
	if !health[0] || !health[1] || health[2] {
		t.Fatalf("lane routing health = %v, want [true true false]", health)
	}
	lanes, healthy := setup.liveLanes()
	if healthy != 2 || len(lanes) != 3 {
		t.Fatalf("/health lanes view: healthy=%d lanes=%d", healthy, len(lanes))
	}
	if lanes[2].Healthy || !strings.Contains(lanes[2].Reason, "unreachable") {
		t.Fatalf("down lane attestation = %+v", lanes[2])
	}
	if lanes[0].BuildSHA != "sha-a" || lanes[0].BuildType != "Release" || lanes[0].ProtocolVersion != 1 {
		t.Fatalf("healthy lane attestation incomplete: %+v", lanes[0])
	}
}

func TestDaemonLaneMonitorReAdmitsRecoveredLaneWithoutOverAdmitting(t *testing.T) {
	dir := t.TempDir()
	sockets := []string{
		filepath.Join(dir, "a.sock"),
		filepath.Join(dir, "b.sock"),
	}
	startLaneTestDaemon(t, sockets[0], laneTestDeclaration("sha-a", "Release", "vignette"))
	startLaneTestDaemon(t, sockets[1], laneTestDeclaration("sha-a", "Release", "vignette"))

	cfg := laneTestConfig(sockets, "fail_closed")
	setup, err := setupDaemonLanes(context.Background(), cfg, laneTestSnapshot("sha-a"))
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if setup.gpuLanes != 2 {
		t.Fatalf("startup gpuLanes = %d, want 2", setup.gpuLanes)
	}

	// The second daemon disappears: the monitor's re-probe withdraws it from
	// routing and /health.
	setup.sockets[1] = filepath.Join(dir, "missing.sock")
	setup.opts.ProbeTimeout = 300 * time.Millisecond
	setup.reprobe(context.Background(), nil)
	if health := setup.controller.LaneHealth(); !health[0] || health[1] {
		t.Fatalf("after loss lane health = %v, want [true false]", health)
	}
	if _, healthy := setup.liveLanes(); healthy != 1 {
		t.Fatalf("healthy lanes after loss = %d, want 1", healthy)
	}
	if setup.gpuLanes != 2 {
		t.Fatalf("admitted capacity must stay the startup-proven value, got %d", setup.gpuLanes)
	}

	// The lane comes back on its real socket: it is re-admitted to routing.
	setup.sockets[1] = sockets[1]
	setup.reprobe(context.Background(), nil)
	if health := setup.controller.LaneHealth(); !health[0] || !health[1] {
		t.Fatalf("after recovery lane health = %v, want [true true]", health)
	}
	if _, healthy := setup.liveLanes(); healthy != 2 {
		t.Fatalf("healthy lanes after recovery = %d, want 2", healthy)
	}
}
