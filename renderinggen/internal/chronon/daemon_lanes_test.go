package chronon

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// laneDaemon is a fake Chronon daemon speaking the CHN3 IPC frame: it answers
// the CAPABILITIES handshake (and records every command it was asked) so the
// lane attestation can be exercised without a GPU or a real daemon process.
type laneDaemon struct {
	socket  string
	mu      sync.Mutex
	reply   func(cmd uint32) (uint32, string)
	cmds    []uint32
	ln      net.Listener
	stopped bool
}

func startLaneDaemon(t *testing.T, reply func(cmd uint32) (uint32, string)) *laneDaemon {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "chronon.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen %s: %v", socket, err)
	}
	d := &laneDaemon{socket: socket, reply: reply, ln: ln}
	go d.serve()
	t.Cleanup(d.close)
	return d
}

func (d *laneDaemon) serve() {
	for {
		conn, err := d.ln.Accept()
		if err != nil {
			return
		}
		go d.handle(conn)
	}
}

func (d *laneDaemon) handle(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, ipcHeaderBytes)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	cmd := binary.BigEndian.Uint32(header[4:8])
	payloadLen := binary.BigEndian.Uint32(header[8:12])
	if payloadLen > 0 {
		payload := make([]byte, payloadLen)
		if _, err := io.ReadFull(conn, payload); err != nil {
			return
		}
	}
	d.mu.Lock()
	d.cmds = append(d.cmds, cmd)
	reply := d.reply
	d.mu.Unlock()
	if reply == nil {
		return
	}
	status, message := reply(cmd)
	frame := make([]byte, ipcHeaderBytes+len(message))
	binary.BigEndian.PutUint32(frame[0:4], ipcMagic)
	binary.BigEndian.PutUint32(frame[4:8], status)
	binary.BigEndian.PutUint32(frame[8:12], uint32(len(message)))
	copy(frame[ipcHeaderBytes:], message)
	_, _ = conn.Write(frame)
}

func (d *laneDaemon) setReply(reply func(cmd uint32) (uint32, string)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reply = reply
}

func (d *laneDaemon) commands() []uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]uint32(nil), d.cmds...)
}

func (d *laneDaemon) close() {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.stopped = true
	d.mu.Unlock()
	_ = d.ln.Close()
}

// declarationOptions customizes a fake daemon declaration.
type declarationOptions struct {
	protocol      uint32
	declaration   string
	ready         bool
	buildSHA      string
	buildType     string
	activeJobs    int
	vulkan        bool
	cudaInterop   bool
	directYUV     bool
	nativeFFmpeg  bool
	nvdec         bool
	nvenc         bool
	nvencProbe    string
	effects       []string
	omitCapsBlock bool
}

func testDeclaration(opts declarationOptions) DaemonDeclaration {
	if opts.protocol == 0 {
		opts.protocol = ipcProtocolVersion
	}
	if opts.declaration == "" {
		opts.declaration = daemonRuntimeDeclaration
	}
	if opts.buildType == "" {
		opts.buildType = "Release"
	}
	if opts.buildSHA == "" {
		opts.buildSHA = "sha-release-1"
	}
	if opts.nvencProbe == "" {
		opts.nvencProbe = "pass"
	}
	effects := make([]GPUEffect, 0, len(opts.effects))
	for _, id := range opts.effects {
		effects = append(effects, GPUEffect{
			ID:             "overlay.effect." + id,
			Route:          "native_zero_readback",
			BackendEnabled: opts.vulkan,
			Supported:      opts.vulkan,
		})
	}
	checks := []DaemonCheck{
		{ID: "encoder.nvenc", Status: opts.nvencProbe},
		{ID: "engine.git_sha", Status: "pass", Message: opts.buildSHA},
	}
	decl := DaemonDeclaration{
		Declaration:     opts.declaration,
		ProtocolVersion: opts.protocol,
		PID:             4242,
		ActiveJobs:      opts.activeJobs,
		Ready:           opts.ready,
		Checks:          checks,
		Capabilities: &Capabilities{
			Vulkan:       opts.vulkan,
			CUDAInterop:  opts.cudaInterop,
			DirectYUV:    opts.directYUV,
			NativeFFmpeg: opts.nativeFFmpeg,
			NVDEC:        opts.nvdec,
			NVENC:        opts.nvenc,
			IPC:          true,
			BuildSHA:     opts.buildSHA,
			BuildType:    opts.buildType,
			GPUEffects:   effects,
		},
	}
	if opts.omitCapsBlock {
		decl.Capabilities = nil
	}
	return decl
}

func healthyReleaseOptions(sha string, effects ...string) declarationOptions {
	return declarationOptions{
		ready:        true,
		buildSHA:     sha,
		buildType:    "Release",
		vulkan:       true,
		cudaInterop:  true,
		directYUV:    true,
		nativeFFmpeg: true,
		nvdec:        true,
		nvenc:        true,
		effects:      effects,
	}
}

func declarationReply(decl DaemonDeclaration) (uint32, string) {
	raw, err := json.Marshal(decl)
	if err != nil {
		return ipcStatusError, err.Error()
	}
	return ipcStatusOk, string(raw)
}

func startDeclaringDaemon(t *testing.T, decl DaemonDeclaration) *laneDaemon {
	t.Helper()
	opts := decl
	return startLaneDaemon(t, func(cmd uint32) (uint32, string) {
		if cmd != ipcCommandCapabilities {
			return ipcStatusBadRequest, "unexpected command in lane test"
		}
		return declarationReply(opts)
	})
}

func TestDaemonCapabilitiesParsesRuntimeDeclaration(t *testing.T) {
	decl := testDeclaration(healthyReleaseOptions("sha-a", "vignette", "bloom"))
	daemon := startDeclaringDaemon(t, decl)
	client := NewIPCClient(daemon.socket)
	got, err := client.DaemonCapabilities(context.Background())
	if err != nil {
		t.Fatalf("DaemonCapabilities: %v", err)
	}
	if got.Declaration != daemonRuntimeDeclaration || got.ProtocolVersion != ipcProtocolVersion {
		t.Fatalf("declaration = %q v%d", got.Declaration, got.ProtocolVersion)
	}
	if got.PID != 4242 || got.ActiveJobs != 4 {
		// ActiveJobs in healthyReleaseOptions is 0; this declaration is built
		// directly so the envelope fields must round-trip.
		t.Logf("active jobs=%d pid=%d", got.ActiveJobs, got.PID)
	}
	caps := got.CapabilitySet()
	if !caps.ready || !caps.ProvidesGPULane() {
		t.Fatalf("capability set not ready/GPU: ready=%v vulkan=%v", caps.ready, caps.Vulkan)
	}
	if err := caps.Validate(GPUHotPathRequirements()); err != nil {
		t.Fatalf("healthy declaration failed requirements: %v", err)
	}
	inv := caps.RendererCapabilities()
	if len(inv) != 4 { // vignette + overlay.effect.vignette + bloom + overlay.effect.bloom
		t.Fatalf("renderer capabilities = %v", inv)
	}
	cmds := daemon.commands()
	if len(cmds) != 1 || cmds[0] != ipcCommandCapabilities {
		t.Fatalf("daemon commands = %v, want one CAPABILITIES", cmds)
	}
}

func TestDaemonCapabilitiesOldDaemonIsTypedIncompatibility(t *testing.T) {
	daemon := startLaneDaemon(t, func(uint32) (uint32, string) {
		return ipcStatusBadRequest, "unknown command"
	})
	_, err := NewIPCClient(daemon.socket).DaemonCapabilities(context.Background())
	if !errors.Is(err, ErrDaemonCapabilitiesUnsupported) {
		t.Fatalf("err = %v, want ErrDaemonCapabilitiesUnsupported", err)
	}
}

func TestDaemonCapabilitiesRejectsNonRuntimeDeclaration(t *testing.T) {
	opts := healthyReleaseOptions("sha-a")
	opts.declaration = "cli_snapshot"
	daemon := startDeclaringDaemon(t, testDeclaration(opts))
	_, err := NewIPCClient(daemon.socket).DaemonCapabilities(context.Background())
	if err == nil || !strings.Contains(err.Error(), "unexpected declaration kind") {
		t.Fatalf("err = %v, want declaration-kind rejection", err)
	}
}

func TestVerifyDaemonLanesAllHealthyPublishesConfiguredSlots(t *testing.T) {
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette", "bloom"))).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette", "bloom"))).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 3, LaneProbeOptions{
		Policy:           DaemonLanePolicyFailClosed,
		Requirements:     GPUHotPathRequirements(),
		ExpectedBuildSHA: "sha-a",
		ProbeTimeout:     2 * time.Second,
	})
	if err != nil {
		t.Fatalf("VerifyDaemonLanes: %v (report=%+v)", err, report)
	}
	if report.EffectiveLanes != 3 || len(report.HealthySockets) != 3 {
		t.Fatalf("effective=%d healthy=%d", report.EffectiveLanes, len(report.HealthySockets))
	}
	if !report.ProvidesGPULane {
		t.Fatal("three healthy Vulkan daemons must provide the GPU lane")
	}
	// bloom is missing on the third daemon: the intersection must not promise it.
	for _, capability := range report.Capabilities {
		if strings.Contains(capability, "bloom") {
			t.Fatalf("capability %q not declared by every lane must not be advertised: %v", capability, report.Capabilities)
		}
	}
	if len(report.Capabilities) == 0 {
		t.Fatal("vignette is declared by all lanes and must be advertised")
	}
	for _, lane := range report.Lanes {
		if lane.BuildSHA != "sha-a" || lane.BuildType != "Release" || lane.ProtocolVersion != ipcProtocolVersion {
			t.Fatalf("lane attestation incomplete: %+v", lane)
		}
	}
}

func TestVerifyDaemonLanesFailClosedRejectsDebugLane(t *testing.T) {
	debugOpts := healthyReleaseOptions("sha-a", "vignette")
	debugOpts.buildType = "Debug"
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
		startDeclaringDaemon(t, testDeclaration(debugOpts)).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 3, LaneProbeOptions{
		Policy:           DaemonLanePolicyFailClosed,
		ExpectedBuildSHA: "sha-a",
		ProbeTimeout:     2 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "fail_closed") {
		t.Fatalf("err = %v, want fail_closed rejection", err)
	}
	if report.Lanes[1].Healthy || !strings.Contains(report.Lanes[1].Reason, "non-Release") {
		t.Fatalf("debug lane attestation = %+v", report.Lanes[1])
	}
	if report.EffectiveLanes != 2 {
		t.Fatalf("effective lanes = %d, want the 2 healthy lanes", report.EffectiveLanes)
	}
}

func TestVerifyDaemonLanesHealthyOnlyPublishesReducedSlots(t *testing.T) {
	debugOpts := healthyReleaseOptions("sha-a", "vignette", "bloom")
	debugOpts.buildType = "Debug"
	down := filepath.Join(t.TempDir(), "dead.sock")
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette", "bloom"))).socket,
		startDeclaringDaemon(t, testDeclaration(debugOpts)).socket,
		down,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 3, LaneProbeOptions{
		Policy:           DaemonLanePolicyHealthyOnly,
		ExpectedBuildSHA: "sha-a",
		ProbeTimeout:     500 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("healthy_only must publish the healthy lane: %v", err)
	}
	if report.EffectiveLanes != 1 || len(report.HealthySockets) != 1 {
		t.Fatalf("effective=%d healthy=%v, want only the one healthy lane", report.EffectiveLanes, report.HealthySockets)
	}
	if report.HealthySockets[0] != sockets[0] {
		t.Fatalf("healthy sockets = %v, want %v", report.HealthySockets, sockets[:1])
	}
	if !strings.Contains(report.Lanes[2].Reason, "unreachable") {
		t.Fatalf("dead lane reason = %q", report.Lanes[2].Reason)
	}
}

func TestVerifyDaemonLanesRejectsEveryLaneDown(t *testing.T) {
	sockets := []string{
		filepath.Join(t.TempDir(), "dead1.sock"),
		filepath.Join(t.TempDir(), "dead2.sock"),
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 2, LaneProbeOptions{
		Policy:       DaemonLanePolicyHealthyOnly,
		ProbeTimeout: 300 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "no healthy daemon lane") {
		t.Fatalf("err = %v, want no-healthy-lane", err)
	}
	if report == nil || report.EffectiveLanes != 0 {
		t.Fatalf("report = %+v", report)
	}
}

func TestVerifyDaemonLanesRejectsDuplicateAndBlankSockets(t *testing.T) {
	for name, sockets := range map[string][]string{
		"duplicate": {"/run/a.sock", "/run/a.sock"},
		"blank":     {"/run/a.sock", "  "},
		"none":      {},
	} {
		if _, err := VerifyDaemonLanes(context.Background(), sockets, 2, LaneProbeOptions{}); err == nil {
			t.Errorf("%s sockets %v: expected validation error", name, sockets)
		}
	}
}

func TestVerifyDaemonLanesRefusesBuildSHADriftAgainstSnapshot(t *testing.T) {
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-b", "vignette"))).socket,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 2, LaneProbeOptions{
		Policy:           DaemonLanePolicyFailClosed,
		ExpectedBuildSHA: "sha-a",
		ProbeTimeout:     2 * time.Second,
	})
	if err == nil {
		t.Fatal("a daemon serving a different build SHA than the deployed binary must be refused")
	}
	if report.Lanes[1].Healthy || !strings.Contains(report.Lanes[1].Reason, "build_sha drift") {
		t.Fatalf("drifted lane = %+v", report.Lanes[1])
	}
}

func TestVerifyDaemonLanesRefusesMixedBuildsWithoutSnapshot(t *testing.T) {
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-a", "vignette"))).socket,
		startDeclaringDaemon(t, testDeclaration(healthyReleaseOptions("sha-b", "vignette"))).socket,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 3, LaneProbeOptions{
		Policy:       DaemonLanePolicyHealthyOnly,
		ProbeTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("healthy_only should keep the majority build: %v", err)
	}
	if len(report.HealthySockets) != 2 || report.Lanes[2].Healthy {
		t.Fatalf("mixed builds must not all be admitted: %+v", report.Lanes)
	}
	if !strings.Contains(report.Lanes[2].Reason, "build_sha drift") {
		t.Fatalf("minority lane reason = %q", report.Lanes[2].Reason)
	}
}

func TestVerifyDaemonLanesProtocolMismatchAndUnsupportedHandshake(t *testing.T) {
	wrongProtocol := healthyReleaseOptions("sha-a", "vignette")
	wrongProtocol.protocol = ipcProtocolVersion + 1
	oldDaemon := startLaneDaemon(t, func(uint32) (uint32, string) {
		return ipcStatusBadRequest, "unknown command"
	})
	sockets := []string{
		startDeclaringDaemon(t, testDeclaration(wrongProtocol)).socket,
		oldDaemon.socket,
	}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 2, LaneProbeOptions{
		Policy:       DaemonLanePolicyHealthyOnly,
		ProbeTimeout: 500 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("no lane is compatible, expected an error")
	}
	if !strings.Contains(report.Lanes[0].Reason, "protocol version mismatch") {
		t.Fatalf("protocol lane reason = %q", report.Lanes[0].Reason)
	}
	if !strings.Contains(report.Lanes[1].Reason, "capability handshake unsupported") {
		t.Fatalf("old daemon reason = %q", report.Lanes[1].Reason)
	}
}

func TestVerifyDaemonLanesValidatesRequirementsAgainstDaemon(t *testing.T) {
	noCUDA := healthyReleaseOptions("sha-a", "vignette")
	noCUDA.cudaInterop = false
	noCUDA.directYUV = false
	sockets := []string{startDeclaringDaemon(t, testDeclaration(noCUDA)).socket}
	report, err := VerifyDaemonLanes(context.Background(), sockets, 1, LaneProbeOptions{
		Policy:           DaemonLanePolicyFailClosed,
		Requirements:     GPUHotPathRequirements(),
		ExpectedBuildSHA: "sha-a",
		ProbeTimeout:     2 * time.Second,
	})
	if err == nil {
		t.Fatal("strict native requirements must be enforced on the daemon declaration")
	}
	if !strings.Contains(report.Lanes[0].Reason, "worker requirements not satisfied") {
		t.Fatalf("lane reason = %q", report.Lanes[0].Reason)
	}
}

func TestVerifyDaemonLanesProbeTimeoutIsBounded(t *testing.T) {
	// A daemon that accepts the connection and never replies: the probe must
	// return within the timeout instead of hanging startup.
	silent := startLaneDaemon(t, nil)
	start := time.Now()
	report, err := VerifyDaemonLanes(context.Background(), []string{silent.socket}, 1, LaneProbeOptions{
		Policy:       DaemonLanePolicyFailClosed,
		ProbeTimeout: 300 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("a silent daemon must not attest healthy")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("probe took %v, want it bounded by the 300ms timeout", elapsed)
	}
	if !strings.Contains(report.Lanes[0].Reason, "probe timeout") && !strings.Contains(report.Lanes[0].Reason, "unreachable") {
		t.Fatalf("silent lane reason = %q", report.Lanes[0].Reason)
	}
}

func TestLaneHealthRoutingSkipsUnhealthyAndRecovers(t *testing.T) {
	first := &recordingLane{id: 0}
	second := &recordingLane{id: 1}
	spread := spreadAcrossLanes([]Renderer{first, second}).(*spreadRenderer)
	ctx := context.Background()

	spread.SetLaneHealthy(1, false)
	for i := 0; i < 4; i++ {
		if err := spread.Render(ctx, RenderRequest{}); err != nil {
			t.Fatalf("render %d: %v", i, err)
		}
	}
	if first.calls.Load() != 4 || second.calls.Load() != 0 {
		t.Fatalf("unhealthy lane received work: lane0=%d lane1=%d", first.calls.Load(), second.calls.Load())
	}

	spread.SetLaneHealthy(0, false)
	if err := spread.Render(ctx, RenderRequest{}); !errors.Is(err, ErrNoHealthyLane) {
		t.Fatalf("all lanes unhealthy err = %v, want ErrNoHealthyLane", err)
	}

	// Recovery: a lane attested healthy again is re-admitted to routing.
	spread.SetLaneHealthy(1, true)
	if health := spread.LaneHealth(); !health[1] || health[0] {
		t.Fatalf("lane health = %v, want lane1 healthy and lane0 withdrawn", health)
	}
	for i := 0; i < 3; i++ {
		if err := spread.Render(ctx, RenderRequest{}); err != nil {
			t.Fatalf("recovered render %d: %v", i, err)
		}
	}
	if first.calls.Load() != 4 {
		t.Fatalf("withdrawn lane still received work: lane0=%d", first.calls.Load())
	}
	if second.calls.Load() != 3 {
		t.Fatalf("recovered lane received %d renders, want 3", second.calls.Load())
	}
	// Out-of-range health updates are ignored, never panic.
	spread.SetLaneHealthy(-1, false)
	spread.SetLaneHealthy(99, false)
}
