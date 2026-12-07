// admission_queue.go owns the GPU admission point: the bounded ready queue
// that sits between CPU preparation and the render lanes.
//
// WHY IT EXISTS
// -------------
// The historical prep→GPU hand-off was an unbuffered channel. pipeline_workers
// goroutines prepared jobs and then blocked on the send, so the number of
// prepared jobs waiting for the GPU was a side effect of the CPU pool size, not
// of the lanes that could actually render. The queue also admitted in channel
// wake-up order, which mixes children of different runs and lets one parent
// monopolize a lane.
//
// This type makes the lane the owner of admission:
//   - a token is acquired BEFORE PrepareJob, so a worker never materializes a
//     workspace it cannot admit; the token budget is
//     gpu_lanes*(admission_lookahead+1) (one rendering plus A waiting per
//     lane), independent of pipeline_workers;
//   - the ready queue itself is capped at gpu_lanes*admission_lookahead;
//   - admission is per parent with round-robin rotation, so two runs make
//     progress instead of one starving the other;
//   - the lane releases its token only after the render ends, so the budget
//     counts the job that is actually occupying the GPU.
//
// The queue is deliberately in package main: it is worker scheduling policy,
// not a renderer capability, and its only production caller is runWorkerPools.
package main

import (
	"context"
	"sync"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workermetrics"
)

// admissionQueue is a context-aware bounded queue with per-parent rotation.
// A nil queue is not valid; construct it with newAdmissionQueue.
type admissionQueue struct {
	mu         sync.Mutex
	ready      []*preppedJob
	capacity   int
	tokens     chan struct{}
	changed    chan struct{}
	nextSeq    uint64
	lastServed map[string]uint64
	metrics    *workermetrics.Metrics
}

// newAdmissionQueue builds the admission point for a worker. A non-positive
// lane or lookahead value is clamped to the shipped default (1) so a malformed
// config cannot produce an unbounded queue; config validation rejects negative
// values before this point in production.
func newAdmissionQueue(lanes, lookahead int, metrics *workermetrics.Metrics) *admissionQueue {
	if lanes < 1 {
		lanes = 1
	}
	if lookahead < 1 {
		lookahead = 1
	}
	q := &admissionQueue{
		capacity:   lanes * lookahead,
		tokens:     make(chan struct{}, lanes*(lookahead+1)),
		changed:    make(chan struct{}),
		lastServed: make(map[string]uint64),
		metrics:    metrics,
	}
	for i := 0; i < cap(q.tokens); i++ {
		q.tokens <- struct{}{}
	}
	return q
}

// acquire reserves the right to prepare one job. The token is held until the
// render lane releases it after the render, not when the job leaves the queue:
// a job occupying the GPU still counts against the budget.
func (q *admissionQueue) acquire(ctx context.Context) error {
	select {
	case <-q.tokens:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// release returns one preparation token. It is nil-safe and tolerant of an
// extra release (the channel receive is non-blocking), because a failure path
// must never deadlock the worker.
func (q *admissionQueue) release() {
	if q == nil {
		return
	}
	select {
	case q.tokens <- struct{}{}:
	default:
	}
}

// enqueue appends a prepared job, waiting while the ready queue is full. The
// caller already holds a preparation token, so admission and the queue together
// bound the prepared backlog.
func (q *admissionQueue) enqueue(ctx context.Context, p *preppedJob) error {
	for {
		q.mu.Lock()
		if len(q.ready) < q.capacity {
			q.ready = append(q.ready, p)
			q.broadcastLocked()
			q.mu.Unlock()
			return nil
		}
		changed := q.changed
		q.mu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// dequeue pops the next job according to the per-parent rotation.
func (q *admissionQueue) dequeue(ctx context.Context) (*preppedJob, error) {
	for {
		q.mu.Lock()
		if len(q.ready) > 0 {
			p := q.pickLocked()
			q.broadcastLocked()
			q.mu.Unlock()
			return p, nil
		}
		changed := q.changed
		q.mu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// len reports the number of jobs waiting for a lane. It is advisory: the lane
// uses it only to label its own idle/ready accounting.
func (q *admissionQueue) len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.ready)
}

// pickLocked removes the waiting job whose parent was served least recently.
// A never-served parent has score 0, so a new run is admitted ahead of the
// current one instead of waiting behind its whole child set. Ties keep arrival
// order.
func (q *admissionQueue) pickLocked() *preppedJob {
	best := 0
	bestScore := q.lastServed[parentKey(q.ready[0])]
	for i := 1; i < len(q.ready); i++ {
		score := q.lastServed[parentKey(q.ready[i])]
		if score < bestScore {
			best = i
			bestScore = score
		}
	}
	picked := q.ready[best]
	q.ready = append(q.ready[:best], q.ready[best+1:]...)
	q.nextSeq++
	q.lastServed[parentKey(picked)] = q.nextSeq
	return picked
}

// broadcastLocked wakes every waiting producer and consumer. Closing and
// replacing the channel is the condition-variable equivalent used elsewhere in
// this package; it is safe because all replacements happen under mu.
func (q *admissionQueue) broadcastLocked() {
	close(q.changed)
	q.changed = make(chan struct{})
}

// parentKey groups a job by its run. A job without a parent is its own group,
// so unrelated parent-less jobs still rotate fairly.
func parentKey(p *preppedJob) string {
	if p == nil || p.job == nil {
		return ""
	}
	if p.job.ParentJobID != "" {
		return p.job.ParentJobID
	}
	return "job:" + p.job.ID
}

// laneState is the lane's own view of where its wall time went.
type laneState string

const (
	laneIdle      laneState = "idle"
	laneReady     laneState = "ready"
	laneRendering laneState = "render"
)

// laneAccounting accumulates the three lane states between transitions. The
// production sink is the worker's Prometheus counter; tests inject a fake clock
// and a recording sink. A nil observer is valid.
type laneAccounting struct {
	mu      sync.Mutex
	now     func() time.Time
	observe func(state string, d time.Duration)
	state   laneState
	since   time.Time
	started time.Time
	totals  map[laneState]time.Duration
}

func newLaneAccounting(now func() time.Time, observe func(string, time.Duration)) *laneAccounting {
	if now == nil {
		now = time.Now
	}
	return &laneAccounting{
		now:     now,
		observe: observe,
		totals:  make(map[laneState]time.Duration, 3),
	}
}

// SetState closes the current state interval and opens the next one.
func (a *laneAccounting) SetState(state laneState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.started.IsZero() {
		a.started = now
	}
	if a.state != "" {
		d := now.Sub(a.since)
		if d < 0 {
			d = 0
		}
		a.totals[a.state] += d
		if a.observe != nil {
			a.observe(string(a.state), d)
		}
	}
	a.state = state
	a.since = now
}

// Flush accounts the interval that is still open. Calling it twice is safe:
// the second call sees a zero-length interval.
func (a *laneAccounting) Flush() {
	a.Beat()
}

// Beat closes and reopens the interval the lane is currently in, so a scrape
// sees the time ALREADY spent in that state instead of only the intervals that
// ended in a transition. Without it an idle lane exports nothing at all: the
// counter for its current state exists only once the state changes, and the
// three states then fail to sum to the lane span — which is exactly the
// question these series exist to answer.
func (a *laneAccounting) Beat() {
	a.mu.Lock()
	state := a.state
	a.mu.Unlock()
	if state != "" {
		a.SetState(state)
	}
}

// Snapshot returns a copy of the accumulated durations.
func (a *laneAccounting) Snapshot() map[laneState]time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[laneState]time.Duration, len(a.totals))
	for state, d := range a.totals {
		out[state] = d
	}
	return out
}
