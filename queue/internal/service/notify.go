package service

import (
	"container/list"
	"sync"
)

// Notifier is the SINGLE wake-up signal for long-poll claims (U2).
//
// Both HTTP endpoints — POST /jobs/claim (wait_ms) and POST /jobs/claim/wait
// (max_wait_ms) — are thin wrappers over Service.WaitAndClaim, which is the
// claim-side long-poll loop. WaitAndClaim coalesces wakes via Notifier and
// falls back to bounded re-poll so signal loss cannot stall a worker. The signal
// carries no data: the database (or memory store) remains the single source
// of truth, and every woken waiter re-runs the atomic ClaimState (SKIP
// LOCKED). Submit, ClaimState, Complete, Rendered, Fail, RequeueExpired and
// external NotifyState all call Notify(); WaitAndClaim is the only consumer.
// Producer terminal-state waits use JobStateNotifier (notify_job_state.go),
// whose waiters are keyed by jobID, and each side keeps its own bounded
// re-poll, so neither introduces a competing timer.
// The service re-poll loop (pollDelay 1s→10s exponential) is the third
// mechanism folded into this one Notifier so there are no competing timers.
//
// This is the same semantic split as Postgres LISTEN/NOTIFY — the signal
// only wakes listeners, it never assigns work.
//
// Thundering-herd mitigation: waiters form a FIFO queue and Notify wakes
// exactly ONE waiter (the longest-parked). A broadcast would wake every parked
// claim per state change (one atomic re-claim each), so an N-worker fleet pays
// N claims per submit. Single-wake keeps the steady-state cost at one claim
// per state change. Missed/coalesced wakes can never stall a worker because
// every consumer also runs a bounded re-poll (WaitAndClaim 1s→10s, WaitState
// 250ms→2s): the re-poll is the timeout fallback that delivers the broadcast
// semantic eventually. Broadcast() exists for the multi-job path
// (RequeueExpired requeues n>1): callers that made n jobs claimable wake n
// times or call Broadcast when n exceeds the parked-waiter count.
// TestWaitAndClaimConcurrentSubmitWakeDeliversOnce pins the resulting "N
// waiters, M submits, exactly M claims" invariant.
//
// Structure: the doubly-linked list OWNS the queue order, and present is its
// index (one element per parked channel) so Forget is O(1). There is no second
// set to keep in sync: a channel is parked iff it has an index entry, and both
// are updated in the same critical section. The previous shape kept a slice
// plus a map and scanned BOTH on every Forget, which made N parked waiters
// re-polling cost O(N²) under the same mutex Notify takes.
type Notifier struct {
	mu      sync.Mutex
	queue   list.List                         // FIFO of parked channels; Value is a chan struct{}
	present map[<-chan struct{}]*list.Element // index of the same waiters, for O(1) Forget
}

// NewNotifier creates a ready notifier.
func NewNotifier() *Notifier {
	return &Notifier{present: make(map[<-chan struct{}]*list.Element)}
}

// Notify wakes a single waiter (FIFO: longest-parked first) and is a no-op
// when nobody is parked. Coalescing is intentional: the store is the source
// of truth and each woken waiter re-claims atomically; losers re-park and
// rely on the next Notify or their bounded re-poll.
func (n *Notifier) Notify() {
	n.mu.Lock()
	defer n.mu.Unlock()
	front := n.queue.Front()
	if front == nil {
		return
	}
	ch := front.Value.(chan struct{})
	n.queue.Remove(front)
	delete(n.present, ch)
	close(ch)
}

// Broadcast wakes every current waiter. It is the timeout/multi-job fallback
// for single-wake: use it when n jobs became claimable at once and n single
// wakes would under-notify, or when a wake may have been consumed by a waiter
// whose claim lost the race.
func (n *Notifier) Broadcast() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for front := n.queue.Front(); front != nil; front = n.queue.Front() {
		ch := front.Value.(chan struct{})
		n.queue.Remove(front)
		delete(n.present, ch)
		close(ch)
	}
}

// Done parks the caller in the FIFO waiter queue and returns its private wake
// channel. The caller must call Forget(ch) when it stops waiting (deadline /
// context cancel) so an abandoned waiter does not consume a future single
// wake. A woken channel is already dequeued and must not be forgotten.
func (n *Notifier) Done() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	ch := make(chan struct{})
	if n.present == nil {
		n.present = make(map[<-chan struct{}]*list.Element)
	}
	n.present[ch] = n.queue.PushBack(ch)
	return ch
}

// Forget removes ch from the waiter queue when it was never woken (deadline
// or cancellation). It is a no-op for already-woken channels, and it costs one
// map lookup plus one list unlink instead of a scan of every parked waiter.
func (n *Notifier) Forget(ch <-chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	element, ok := n.present[ch]
	if !ok {
		return
	}
	n.queue.Remove(element)
	delete(n.present, ch)
}
