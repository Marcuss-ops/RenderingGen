// socket_spread.go owns the multi-daemon transport shape: one worker's render
// lanes spread round-robin over N independent Chronon daemon sockets.
//
// WHY IT EXISTS
// -------------
// A worker with gpu_lanes=N talking to ONE daemon does not gain throughput from
// the extra lanes. The daemon serializes them, and the only observable effect
// is a growing prep→GPU rendezvous wait
// (renderinggen_worker_lane_wait_seconds, the same interval gpu_lane_wait_ms
// records per job). Reaching the NVENC multi-session baseline therefore takes
// more than one daemon — one render socket each — which is exactly what
// chronon.socket_paths declares.
//
// This is the spread half of the warm DaemonPool's Render (round-robin over
// per-socket lanes, each lane a LimitConcurrency queue), with one difference
// that matters: the worker neither starts nor owns these daemons. They are the
// operator's units, so this transport only dials them.
//
// BOUNDING
// --------
// Each socket lane caps its own concurrency, so a busy daemon queues its next
// job instead of stalling the whole worker, and the worker's outer cap stays
// the single owner of "how many renders run at once"
// (cmd/renderinggen wraps this renderer in LimitConcurrency(renderer,
// gpu_lanes)). Splitting the worker's lanes over the sockets (rather than
// giving every socket every lane) is what makes the daemon count and the lane
// count agree instead of fighting.
package chronon

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"
)

// ErrNoHealthyLane is returned when every daemon lane of the spread is marked
// unavailable: the worker must fail the render, never route it to a socket the
// lane attestation says is down.
var ErrNoHealthyLane = errors.New("chronon socket spread: no healthy daemon lane")

// LaneHealthController is implemented by the multi-daemon spread renderer so
// the worker's periodic lane probe can withdraw a lane that stopped answering
// and re-admit it once it attests healthy again.
type LaneHealthController interface {
	// SetLaneHealthy flips one lane in/out of routing. The index is the lane's
	// position in the sockets passed to the constructor.
	SetLaneHealthy(index int, healthy bool)
	// LaneHealth returns a snapshot of the routing state per lane.
	LaneHealth() []bool
}

// Compile-time check that the spread renderer exposes health-aware routing.
var _ LaneHealthController = (*spreadRenderer)(nil)

// LanesPerSocket splits totalLanes worker lanes over socketCount sockets. A
// socket never gets zero lanes: the split is ceil(total/sockets), so listing
// more sockets than lanes degrades to one lane per socket. The outer worker cap
// still bounds how many of those lanes may render at once, so the surplus is
// queueing, never extra GPU sessions.
func LanesPerSocket(totalLanes, socketCount int) int {
	if socketCount < 1 {
		return 1
	}
	if totalLanes < 1 {
		totalLanes = 1
	}
	return (totalLanes + socketCount - 1) / socketCount
}

// SpreadAcrossSockets builds the renderer for a multi-daemon worker: renders
// are spread round-robin over one lane per socket, each lane capped at
// LanesPerSocket(totalLanes, len(sockets)) concurrent renders.
//
// An empty list, a blank socket path or a repeated socket is an error rather
// than a degradation: each socket is one daemon, so spreading lanes over a path
// that is not a daemon halves throughput silently.
func SpreadAcrossSockets(sockets []string, totalLanes int) (Renderer, error) {
	return SpreadAcrossSocketsWithStallTimeout(sockets, totalLanes, DefaultStallTimeout)
}

// SpreadAcrossSocketsWithStallTimeout is the configured form used by the
// worker composition root. The compatibility constructor above keeps callers
// on the package default.
func SpreadAcrossSocketsWithStallTimeout(sockets []string, totalLanes int, stallTimeout time.Duration) (Renderer, error) {
	if len(sockets) == 0 {
		return nil, fmt.Errorf("chronon socket spread: at least one daemon socket is required")
	}
	perSocket := LanesPerSocket(totalLanes, len(sockets))
	lanes := make([]Renderer, 0, len(sockets))
	seen := make(map[string]struct{}, len(sockets))
	for _, socket := range sockets {
		trimmed := strings.TrimSpace(socket)
		if trimmed == "" {
			return nil, fmt.Errorf("chronon socket spread: empty daemon socket path")
		}
		if _, duplicate := seen[trimmed]; duplicate {
			return nil, fmt.Errorf("chronon socket spread: socket %q is listed twice; each socket is one daemon", trimmed)
		}
		seen[trimmed] = struct{}{}
		client := NewIPCClient(trimmed)
		client.SetStallTimeout(stallTimeout)
		lanes = append(lanes, LimitConcurrency(client, perSocket))
	}
	return spreadAcrossLanes(lanes), nil
}

// Renderer factory kept separate from the socket plumbing so the spreading
// policy is testable with fake lanes instead of real daemons.
func spreadAcrossLanes(lanes []Renderer) Renderer {
	s := &spreadRenderer{lanes: lanes}
	s.inflight = make([]atomic.Int64, len(lanes))
	s.unhealthy = make([]atomic.Bool, len(lanes))
	return s
}

// spreadRenderer distributes renders over independent lanes least-loaded, not
// round-robin blindly. A lane that is mid-render (or already has queued work)
// receives no further assignment, so the per-socket queue never grows behind a
// customer while another socket idles.
//
// WHY NOT ROUND-ROBIN
// -------------------
// Blind rotation assigns the NEXT lane purely by call order. With heterogeneous
// service times (phrase items ~2 s, map-backed items tens of seconds on a cold
// plate) one bad sequence parks two long renders behind the same lane while
// the other runs dry: the 2026-10-22 golden v16/v18 windows showed a single
// late map item stretching the wall ~40–60 s past every other item's finish.
// Least-loaded assignment bounds the worst case: no lane can be handed a
// second job before an unassigned lane has taken one.
//
// The pick is a lock-free min scan with a CAS increment, so concurrent callers
// cannot double-assign a lane past what its counter says (the increment is
// visible before Render is called), and a lost race simply re-scans.
type spreadRenderer struct {
	lanes []Renderer
	// inflight is the number of renders assigned to each lane that have not
	// returned yet — mid-render plus waiting for that lane's own concurrency
	// cap. The index mirrors lanes.
	inflight []atomic.Int64
	// unhealthy marks a lane the last attestation said cannot serve (socket
	// down, protocol/build mismatch). Unhealthy lanes are skipped by the
	// least-loaded scan; a lane is only re-admitted by SetLaneHealthy(true)
	// after a fresh probe attested it, never by a render retry heuristics.
	unhealthy []atomic.Bool
	next      atomic.Uint64
}

// SetLaneHealthy flips one lane's routing state. Out-of-range indices are
// ignored: the probe owns the topology and a stale index must not panic the
// worker.
func (s *spreadRenderer) SetLaneHealthy(index int, healthy bool) {
	if s == nil || index < 0 || index >= len(s.unhealthy) {
		return
	}
	s.unhealthy[index].Store(!healthy)
}

// LaneHealth returns the current routing state per lane.
func (s *spreadRenderer) LaneHealth() []bool {
	if s == nil {
		return nil
	}
	out := make([]bool, len(s.unhealthy))
	for i := range s.unhealthy {
		out[i] = !s.unhealthy[i].Load()
	}
	return out
}

// Compile-time check that spreadRenderer satisfies Renderer.
var _ Renderer = (*spreadRenderer)(nil)

// SupportsOutputSegments: the P4 segmented batch is ONE request on ONE lane,
// so the spread can carry it exactly when every lane underneath can.
func (s *spreadRenderer) SupportsOutputSegments() bool {
	for _, lane := range s.lanes {
		seg, ok := lane.(OutputSegmentRenderer)
		if !ok || !seg.SupportsOutputSegments() {
			return false
		}
	}
	return len(s.lanes) > 0
}

func (s *spreadRenderer) Render(ctx context.Context, req RenderRequest) error {
	if len(s.lanes) == 0 {
		return fmt.Errorf("chronon socket spread has no lanes")
	}
	if !s.anyHealthyLane() {
		return ErrNoHealthyLane
	}
	slot := s.next.Add(1) - 1
	// Least-loaded scan, starting the sweep at the round-robin cursor so an
	// idle pool still spreads evenly instead of piling on lane 0. Unhealthy
	// lanes are not candidates: routing a job to a socket the attestation says
	// is down would just stall that lane until the stall watchdog fires.
	const noLane = -1
	lane := noLane
	for {
		best := noLane
		bestLoad := int64(math.MaxInt64)
		for offset := range s.lanes {
			index := int((slot + uint64(offset)) % uint64(len(s.lanes)))
			if s.unhealthy[index].Load() {
				continue
			}
			if load := s.inflight[index].Load(); load < bestLoad {
				best, bestLoad = index, load
			}
		}
		if best == noLane {
			// The only healthy lane(s) went unhealthy between the check and
			// the scan: fail closed rather than pick an unavailable socket.
			return ErrNoHealthyLane
		}
		// Claim the slot on the chosen lane. If another caller claimed the
		// same free slot first, rescan: the claim must be exact, not best effort.
		if s.inflight[best].CompareAndSwap(bestLoad, bestLoad+1) {
			lane = best
			break
		}
	}
	defer s.inflight[lane].Add(-1)
	err := s.lanes[lane].Render(ctx, req)
	if errors.Is(err, ErrIPCPreparedStall) {
		// A prepared stall is an endpoint fault, not proof that the render
		// input is bad. Withdraw this socket until a fresh attestation
		// re-admits it; see daemonLaneSetup.reprobe.
		s.unhealthy[lane].Store(true)
	}
	return err
}

func (s *spreadRenderer) anyHealthyLane() bool {
	for i := range s.unhealthy {
		if !s.unhealthy[i].Load() {
			return true
		}
	}
	return false
}
