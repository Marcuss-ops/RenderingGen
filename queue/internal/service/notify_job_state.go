package service

import "sync"

// JobStateNotifier maps a jobID to the producers currently parked in
// WaitState for that specific job. It replaces the claim-side FIFO for the
// producer path: a FIFO wake would wake the longest-parked producer even when
// a different job just reached a terminal state, which both delays the right
// producer until its bounded re-poll and makes the wrong one issue a useless
// query.
//
// The database stays the single source of truth. A wake only tells a producer
// to re-read its job; the local signal can be lost (multi-replica transitions,
// a commit that races the first park), and the bounded re-poll in WaitState
// still delivers the terminal state.
type JobStateNotifier struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]struct{}
}

// NewJobStateNotifier creates a ready notifier.
func NewJobStateNotifier() *JobStateNotifier {
	return &JobStateNotifier{waiters: make(map[string]map[chan struct{}]struct{})}
}

// Wait registers a waiter for jobID and returns its private buffered wake
// channel. The caller must call Forget when it stops waiting; a woken channel
// is already removed, so forgetting it is a no-op.
func (n *JobStateNotifier) Wait(jobID string) chan struct{} {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.waiters == nil {
		n.waiters = make(map[string]map[chan struct{}]struct{})
	}
	set := n.waiters[jobID]
	if set == nil {
		set = make(map[chan struct{}]struct{}, 1)
		n.waiters[jobID] = set
	}
	set[ch] = struct{}{}
	return ch
}

// Forget removes a waiter that stopped waiting (timeout or cancellation).
func (n *JobStateNotifier) Forget(jobID string, ch chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	set, ok := n.waiters[jobID]
	if !ok {
		return
	}
	delete(set, ch)
	if len(set) == 0 {
		delete(n.waiters, jobID)
	}
}

// NotifyJob wakes every producer parked on jobID. Multiple callers may wait on
// the same job (for example two HTTP requests), so all of them must wake.
func (n *JobStateNotifier) NotifyJob(jobID string) {
	n.mu.Lock()
	set := n.waiters[jobID]
	delete(n.waiters, jobID)
	n.mu.Unlock()
	for ch := range set {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Broadcast wakes every parked producer. It is the fallback for external
// notifications that carry no jobID and for lease sweeps that may have moved
// unknown jobs to a terminal state.
func (n *JobStateNotifier) Broadcast() {
	n.mu.Lock()
	all := n.waiters
	n.waiters = make(map[string]map[chan struct{}]struct{})
	n.mu.Unlock()
	for _, set := range all {
		for ch := range set {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

// parked reports the total number of registered waiters. Test seam only.
func (n *JobStateNotifier) parked() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	total := 0
	for _, set := range n.waiters {
		total += len(set)
	}
	return total
}

// parkedFor reports the number of waiters registered for one jobID. Test seam
// only.
func (n *JobStateNotifier) parkedFor(jobID string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.waiters[jobID])
}

// jobs reports the number of jobIDs with at least one registered waiter. Test
// seam only: it catches an empty set left behind after a wrong Forget.
func (n *JobStateNotifier) jobs() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.waiters)
}
