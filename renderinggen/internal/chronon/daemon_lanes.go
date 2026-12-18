// daemon_lanes.go owns the per-daemon capability handshake and the lane
// availability policy (ticket: RenderingGen #2, "3 socket non equivalgono a 3
// GPU lane sane").
//
// WHY IT EXISTS
// -------------
// A worker with gpu_lanes=3 across 3 daemon sockets published `gpu` and its
// effect inventory from a LOCAL `chronon3d_cli doctor --json` snapshot: that
// proves what the binary on disk can do, never that the three processes
// actually serving the sockets are the same release build, speak the same
// protocol, or are even alive. Capacity claimed from a snapshot is capacity the
// queue will hand work to and no daemon may execute.
//
// The declaration therefore comes FROM the daemon itself over the IPC
// CAPABILITIES command: the daemon answers with the canonical doctor report
// (same C++ producer as `doctor --json`) plus a runtime envelope (declaration
// kind, protocol version, pid, active jobs). A CLI snapshot is still used, but
// only as the expected build SHA to compare each daemon against — never as the
// capability proof.
//
// POLICY
// ------
// VerifyDaemonLanes never decides silently what to do with a bad lane:
//   - fail_closed  (default): every configured socket must declare a healthy,
//     Release, same-build, requirements-satisfying daemon. Any deviation is an
//     error carrying the full per-lane report.
//   - healthy_only: the worker serves only the healthy sockets and advertises
//     ONLY the capacity they provide (healthy * lanes-per-socket, capped at the
//     configured count) and only the capabilities every healthy lane declares.
//     Never "3 slots" when 2 daemons serve them.
package chronon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// DaemonLanePolicy decides what the worker does when a configured daemon lane
// cannot serve.
type DaemonLanePolicy string

const (
	// DaemonLanePolicyFailClosed refuses to register a worker whose configured
	// lanes are not all healthy and compatible. This is the default: a worker
	// advertising 3 slots while 2 daemons answer is worse than a worker that
	// does not start.
	DaemonLanePolicyFailClosed DaemonLanePolicy = "fail_closed"
	// DaemonLanePolicyHealthyOnly publishes only the lanes that answered with a
	// compatible daemon, with the reduced slot and capability set they prove.
	DaemonLanePolicyHealthyOnly DaemonLanePolicy = "healthy_only"
)

const (
	// DefaultLaneProbeTimeout bounds ONE daemon capability probe.
	DefaultLaneProbeTimeout = 10 * time.Second
	// DefaultLaneProbeInterval is the periodic re-probe cadence: a lane that
	// was down is re-admitted (and one that died is withdrawn) within one
	// interval, bounded by the probe timeout.
	DefaultLaneProbeInterval = 15 * time.Second
)

// ParseDaemonLanePolicy normalizes the configured policy. Empty means the
// fail-closed default; anything else is rejected at config load.
func ParseDaemonLanePolicy(raw string) (DaemonLanePolicy, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(DaemonLanePolicyFailClosed):
		return DaemonLanePolicyFailClosed, nil
	case string(DaemonLanePolicyHealthyOnly):
		return DaemonLanePolicyHealthyOnly, nil
	default:
		return "", fmt.Errorf("chronon.lane_policy must be %q or %q, got %q",
			DaemonLanePolicyFailClosed, DaemonLanePolicyHealthyOnly, raw)
	}
}

// DaemonCheck mirrors one `doctor --json` check row.
type DaemonCheck struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// DaemonDeclaration is what a RUNNING daemon answers to the IPC CAPABILITIES
// command: the canonical doctor report of that process plus the runtime
// envelope that no on-disk snapshot can prove (declaration kind, wire protocol
// version, pid, active jobs).
type DaemonDeclaration struct {
	Declaration     string        `json:"declaration"`
	ProtocolVersion uint32        `json:"protocol_version"`
	PID             int           `json:"pid"`
	ActiveJobs      int           `json:"active_jobs"`
	Ready           bool          `json:"ready"`
	Capabilities    *Capabilities `json:"capabilities"`
	Checks          []DaemonCheck `json:"checks"`
}

// daemonRuntimeDeclaration is the declaration kind a daemon must report: it
// distinguishes the running daemon's declaration from a CLI `doctor` snapshot.
const daemonRuntimeDeclaration = "daemon_runtime"

// ErrDaemonCapabilitiesUnsupported is the typed compatibility failure of an
// older daemon that does not know the CAPABILITIES command: the lane cannot be
// attested, which is a build mismatch, not a transient transport error.
var ErrDaemonCapabilitiesUnsupported = errors.New(
	"chronon daemon does not support the CAPABILITIES handshake (older than the capability declaration)")

// CapabilitySet returns the canonical capability set of the daemon with the
// doctor verdict (ready + per-check status) attached, so the same
// Capabilities.Validate/RendererCapabilities logic used for the CLI snapshot
// runs against the daemon's own declaration.
func (d *DaemonDeclaration) CapabilitySet() *Capabilities {
	if d == nil {
		return nil
	}
	caps := d.Capabilities
	if caps == nil {
		caps = &Capabilities{}
	}
	caps.ready = d.Ready
	caps.checks = make(map[string]string, len(d.Checks))
	for _, check := range d.Checks {
		caps.checks[check.ID] = check.Status
	}
	return caps
}

// DaemonCapabilities asks the RUNNING daemon at this socket to declare itself.
// An older daemon answers BadRequest "unknown command": that is reported as
// ErrDaemonCapabilitiesUnsupported so callers can name the incompatibility
// instead of calling it a timeout.
func (c *IPCClient) DaemonCapabilities(ctx context.Context) (*DaemonDeclaration, error) {
	ctx, cancel := c.serviceContext(ctx)
	defer cancel()
	status, message, err := c.request(ctx, ipcCommandCapabilities, nil)
	if err != nil {
		return nil, err
	}
	if status == ipcStatusBadRequest && strings.Contains(strings.ToLower(message), "unknown command") {
		return nil, ErrDaemonCapabilitiesUnsupported
	}
	if status != ipcStatusOk {
		return nil, ipcReplyError("capabilities", status, message)
	}
	var decl DaemonDeclaration
	if err := json.Unmarshal([]byte(message), &decl); err != nil {
		return nil, fmt.Errorf("ipc capabilities: decode daemon declaration: %w", err)
	}
	if decl.Capabilities == nil {
		return nil, fmt.Errorf("ipc capabilities: daemon declaration has no capabilities block")
	}
	if decl.Declaration != daemonRuntimeDeclaration {
		return nil, fmt.Errorf("ipc capabilities: unexpected declaration kind %q (want %q); a CLI doctor snapshot is not a daemon runtime declaration",
			decl.Declaration, daemonRuntimeDeclaration)
	}
	return &decl, nil
}

// DaemonLaneStatus is the attestation of ONE configured daemon socket. Static
// declaration (build, protocol, capabilities) and temporary availability
// (healthy, active jobs, last probe) are separate fields: a healthy lane that
// is busy is still capable; a capable build that stopped answering is not
// available.
type DaemonLaneStatus struct {
	Socket             string    `json:"socket"`
	Healthy            bool      `json:"healthy"`
	CheckedAt          time.Time `json:"checked_at"`
	Declaration        string    `json:"declaration,omitempty"`
	ProtocolVersion    uint32    `json:"protocol_version,omitempty"`
	PID                int       `json:"pid,omitempty"`
	BuildSHA           string    `json:"build_sha,omitempty"`
	BuildType          string    `json:"build_type,omitempty"`
	ActiveJobs         int       `json:"active_jobs,omitempty"`
	ProvidesGPULane    bool      `json:"provides_gpu_lane,omitempty"`
	StaticCapabilities []string  `json:"static_capabilities,omitempty"`
	Reason             string    `json:"reason,omitempty"`
}

// LaneProbeOptions carries the expectations a daemon declaration is checked
// against.
type LaneProbeOptions struct {
	// Policy is the declared behaviour for unhealthy lanes (default fail_closed).
	Policy DaemonLanePolicy
	// Requirements are the capability requirements of this worker's config
	// (strict native -> GPU hot-path requirements). Zero value checks only
	// ready, protocol, Release build, build SHA and the capability handshake.
	Requirements Requirements
	// ExpectedBuildSHA, when non-empty, is the build SHA of the CLI snapshot on
	// disk: a daemon reporting any other SHA is drifted from the deployed
	// binary and is refused.
	ExpectedBuildSHA string
	// AllowNonRelease mirrors RENDERINGGEN_ALLOW_DEBUG_CHRONON=1 for dev hosts.
	AllowNonRelease bool
	// ProbeTimeout bounds one daemon probe (default DefaultLaneProbeTimeout).
	ProbeTimeout time.Duration
}

// LaneProbeReport is the full per-lane attestation plus the capacity and
// capability set the healthy lanes actually prove.
type LaneProbeReport struct {
	CheckedAt      time.Time          `json:"checked_at"`
	Policy         DaemonLanePolicy   `json:"policy"`
	RequestedLanes int                `json:"requested_lanes"`
	Lanes          []DaemonLaneStatus `json:"lanes"`
	HealthySockets []string           `json:"healthy_sockets,omitempty"`
	// EffectiveLanes is the number of GPU lanes the healthy daemons can serve:
	// healthySockets * lanes-per-socket, capped at RequestedLanes. This is the
	// number the worker may advertise and run, never the configured count.
	EffectiveLanes int `json:"effective_lanes"`
	// Capabilities is the intersection of the static capability vocabulary of
	// every healthy lane: a capability only one lane declares is not advertised
	// because the spread may route the job to another lane.
	Capabilities    []string `json:"capabilities,omitempty"`
	ProvidesGPULane bool     `json:"provides_gpu_lane,omitempty"`
}

// VerifyDaemonLanes probes every configured socket over the IPC capability
// handshake and returns the per-lane attestation plus the capacity and
// capabilities the healthy lanes prove.
//
// It returns an error when no lane is healthy, or when the policy is
// fail_closed and any configured lane is unhealthy; the report is returned even
// with an error so the caller can log why.
func VerifyDaemonLanes(ctx context.Context, sockets []string, requestedLanes int, opts LaneProbeOptions) (*LaneProbeReport, error) {
	if err := validateLaneSockets(sockets); err != nil {
		return nil, err
	}
	opts = normalizeLaneProbeOptions(opts)
	report := &LaneProbeReport{
		CheckedAt:      time.Now().UTC(),
		Policy:         opts.Policy,
		RequestedLanes: requestedLanes,
		Lanes:          make([]DaemonLaneStatus, len(sockets)),
	}
	probeAllLanes(ctx, sockets, opts, report.Lanes)
	enforceLaneBuildConsensus(report.Lanes, opts.ExpectedBuildSHA)
	summarizeLaneReport(report, requestedLanes, len(sockets))
	return report, laneReportVerdict(report)
}

func normalizeLaneProbeOptions(opts LaneProbeOptions) LaneProbeOptions {
	if opts.Policy == "" {
		opts.Policy = DaemonLanePolicyFailClosed
	}
	if opts.ProbeTimeout <= 0 {
		opts.ProbeTimeout = DefaultLaneProbeTimeout
	}
	return opts
}

func validateLaneSockets(sockets []string) error {
	if len(sockets) == 0 {
		return fmt.Errorf("daemon lanes: at least one daemon socket is required")
	}
	seen := make(map[string]struct{}, len(sockets))
	for _, socket := range sockets {
		trimmed := strings.TrimSpace(socket)
		if trimmed == "" {
			return fmt.Errorf("daemon lanes: empty daemon socket path")
		}
		if _, dup := seen[trimmed]; dup {
			return fmt.Errorf("daemon lanes: socket %q is listed twice; each socket is one daemon", trimmed)
		}
		seen[trimmed] = struct{}{}
	}
	return nil
}

// probeAllLanes probes every socket concurrently: a dead socket must not delay
// the attestation of the live ones by its full timeout.
func probeAllLanes(ctx context.Context, sockets []string, opts LaneProbeOptions, out []DaemonLaneStatus) {
	var wg sync.WaitGroup
	for i, socket := range sockets {
		wg.Add(1)
		go func(index int, path string) {
			defer wg.Done()
			out[index] = probeDaemonLane(ctx, path, opts)
		}(i, socket)
	}
	wg.Wait()
}

func probeDaemonLane(ctx context.Context, socket string, opts LaneProbeOptions) DaemonLaneStatus {
	status := DaemonLaneStatus{Socket: socket, CheckedAt: time.Now().UTC()}
	client := NewIPCClient(socket)
	client.SetStallTimeout(opts.ProbeTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, opts.ProbeTimeout)
	defer cancel()
	decl, err := client.DaemonCapabilities(probeCtx)
	if err != nil {
		status.Reason = laneProbeFailureReason(err)
		return status
	}
	fillLaneDeclaration(&status, decl)
	if reason := laneDeclarationReason(decl.CapabilitySet(), decl, opts); reason != "" {
		status.Reason = reason
		return status
	}
	status.Healthy = true
	return status
}

func laneProbeFailureReason(err error) string {
	switch {
	case errors.Is(err, ErrDaemonCapabilitiesUnsupported):
		return "capability handshake unsupported: " + err.Error()
	case isProbeTimeout(err):
		return "probe timeout: " + err.Error()
	default:
		return "unreachable: " + err.Error()
	}
}

func isProbeTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	var t timeout
	if errors.As(err, &t) && t.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func fillLaneDeclaration(status *DaemonLaneStatus, decl *DaemonDeclaration) {
	caps := decl.CapabilitySet()
	status.Declaration = decl.Declaration
	status.ProtocolVersion = decl.ProtocolVersion
	status.PID = decl.PID
	status.ActiveJobs = decl.ActiveJobs
	status.BuildSHA = strings.TrimSpace(caps.BuildSHA)
	status.BuildType = strings.TrimSpace(caps.BuildType)
	status.ProvidesGPULane = caps.ProvidesGPULane()
	status.StaticCapabilities = caps.RendererCapabilities()
}

// laneDeclarationReason returns the FIRST reason this daemon cannot serve this
// worker, or "" when it can. Static incompatibilities (protocol, build type,
// build SHA, required capabilities) come before availability so the reason
// names the fix, not a symptom.
func laneDeclarationReason(caps *Capabilities, decl *DaemonDeclaration, opts LaneProbeOptions) string {
	if decl.ProtocolVersion != ipcProtocolVersion {
		return fmt.Sprintf("protocol version mismatch: daemon v%d, client v%d", decl.ProtocolVersion, ipcProtocolVersion)
	}
	if !caps.ready {
		return "daemon doctor reports the environment NOT ready"
	}
	if !strings.EqualFold(caps.BuildType, "Release") && !opts.AllowNonRelease {
		buildType := caps.BuildType
		if buildType == "" {
			buildType = "unknown"
		}
		return fmt.Sprintf("non-Release daemon build (build_type=%s)", buildType)
	}
	if caps.BuildSHA == "" {
		return "daemon build_sha is unknown; the revision serving this socket cannot be attested"
	}
	if opts.ExpectedBuildSHA != "" && !strings.EqualFold(caps.BuildSHA, opts.ExpectedBuildSHA) {
		return fmt.Sprintf("build_sha drift: daemon %s vs deployed CLI snapshot %s", caps.BuildSHA, opts.ExpectedBuildSHA)
	}
	if err := caps.Validate(opts.Requirements); err != nil {
		return err.Error()
	}
	return ""
}

// enforceLaneBuildConsensus refuses a lane that speaks a different build than
// the rest when no expected SHA was configured: mixing releases behind one
// worker means the same plan can render differently depending on which socket
// the spread picked.
func enforceLaneBuildConsensus(lanes []DaemonLaneStatus, expected string) {
	if expected != "" {
		return
	}
	reference, mixed := laneMajorityBuildSHA(lanes)
	if !mixed {
		return
	}
	for i := range lanes {
		if lanes[i].Healthy && !strings.EqualFold(lanes[i].BuildSHA, reference) {
			lanes[i].Healthy = false
			lanes[i].Reason = fmt.Sprintf("build_sha drift: daemon %s differs from the lane majority %s",
				lanes[i].BuildSHA, reference)
		}
	}
}

// laneMajorityBuildSHA returns the build SHA most healthy lanes declare and
// whether the lanes disagree at all. Ties keep the earliest lane that reached
// the count, so the decision is deterministic for a given socket order.
func laneMajorityBuildSHA(lanes []DaemonLaneStatus) (string, bool) {
	counts := make(map[string]int)
	reference, best, distinct := "", 0, 0
	for i := range lanes {
		if !lanes[i].Healthy || lanes[i].BuildSHA == "" {
			continue
		}
		sha := lanes[i].BuildSHA
		if counts[sha] == 0 {
			distinct++
		}
		counts[sha]++
		if counts[sha] > best {
			reference, best = sha, counts[sha]
		}
	}
	return reference, distinct > 1
}

// summarizeLaneReport computes the capacity and capability set the healthy
// lanes actually prove.
func summarizeLaneReport(report *LaneProbeReport, requestedLanes, socketCount int) {
	healthy := make([]DaemonLaneStatus, 0, len(report.Lanes))
	report.HealthySockets = report.HealthySockets[:0]
	for _, lane := range report.Lanes {
		if !lane.Healthy {
			continue
		}
		healthy = append(healthy, lane)
		report.HealthySockets = append(report.HealthySockets, lane.Socket)
	}
	if len(healthy) == 0 {
		return
	}
	perSocket := LanesPerSocket(requestedLanes, socketCount)
	effective := len(healthy) * perSocket
	if requestedLanes > 0 && effective > requestedLanes {
		effective = requestedLanes
	}
	report.EffectiveLanes = effective
	report.Capabilities = intersectLaneCapabilities(healthy)
	report.ProvidesGPULane = true
	for _, lane := range healthy {
		if !lane.ProvidesGPULane {
			report.ProvidesGPULane = false
		}
	}
}

// intersectLaneCapabilities keeps the capabilities EVERY healthy lane declared,
// in the order of the first lane, so the advertised inventory never promises an
// effect one lane of the spread cannot render.
func intersectLaneCapabilities(healthy []DaemonLaneStatus) []string {
	if len(healthy) == 0 {
		return nil
	}
	counts := make(map[string]int)
	order := make([]string, 0, len(healthy[0].StaticCapabilities))
	for _, lane := range healthy {
		seen := make(map[string]struct{}, len(lane.StaticCapabilities))
		for _, capability := range lane.StaticCapabilities {
			if _, dup := seen[capability]; dup {
				continue
			}
			seen[capability] = struct{}{}
			if counts[capability] == 0 {
				order = append(order, capability)
			}
			counts[capability]++
		}
	}
	out := make([]string, 0, len(order))
	for _, capability := range order {
		if counts[capability] == len(healthy) {
			out = append(out, capability)
		}
	}
	return out
}

// laneReportVerdict applies the policy to the attestation.
func laneReportVerdict(report *LaneProbeReport) error {
	if report == nil {
		return fmt.Errorf("daemon lanes: no attestation")
	}
	if len(report.HealthySockets) == 0 {
		return fmt.Errorf("daemon lanes: no healthy daemon lane (%s)", describeUnhealthyLanes(report.Lanes))
	}
	if report.Policy == DaemonLanePolicyFailClosed && len(report.HealthySockets) < len(report.Lanes) {
		return fmt.Errorf("daemon lanes: fail_closed policy and %d of %d lanes are unavailable (%s)",
			len(report.Lanes)-len(report.HealthySockets), len(report.Lanes), describeUnhealthyLanes(report.Lanes))
	}
	return nil
}

func describeUnhealthyLanes(lanes []DaemonLaneStatus) string {
	parts := make([]string, 0, len(lanes))
	for _, lane := range lanes {
		if lane.Healthy {
			continue
		}
		reason := lane.Reason
		if reason == "" {
			reason = "unhealthy"
		}
		parts = append(parts, fmt.Sprintf("%s: %s", lane.Socket, reason))
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, "; ")
}
