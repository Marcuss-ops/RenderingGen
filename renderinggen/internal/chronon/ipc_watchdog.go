package chronon

// IPC render watchdog: the non-idempotent render request owns one connection
// while a second connection observes daemon lifecycle and output progress.
// A render that produces neither is aborted with ErrIPCStallTimeout.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// PreparedStallError carries the concrete endpoint and job state behind a
// "remained prepared" timeout. Callers use it to quarantine the socket and to
// avoid blaming the render plan for a daemon admission fault.
type PreparedStallError struct {
	JobIDs         []string
	Socket         string
	SubmittedAt    time.Time
	Wait           time.Duration
	LastState      string
	FramesDone     int64
	FramesTotal    int64
	ActiveJobsHint int
}

func (e *PreparedStallError) Error() string {
	return fmt.Sprintf("%v: job(s) %s remained prepared for %s on socket %s (submitted %s, state=%s frames=%d/%d)",
		ErrIPCPreparedStall, strings.Join(e.JobIDs, ","), e.Wait, e.Socket,
		e.SubmittedAt.UTC().Format(time.RFC3339), e.LastState, e.FramesDone, e.FramesTotal)
}

func (e *PreparedStallError) Unwrap() []error {
	return []error{ErrIPCStallTimeout, ErrIPCPreparedStall}
}

type ipcRequestResult struct {
	status  uint32
	message string
	err     error
}

type outputStamp struct {
	size    int64
	modTime time.Time
	valid   bool
}

const ipcStatusPollTimeout = 5 * time.Second

// requestRenderWithProgress keeps the non-idempotent render request on its own
// connection while a second connection observes liveness. The signals are the
// daemon lifecycle (GET_JOB_STATUS) and the bytes the daemon writes to the
// output or its .chronon.tmp sibling. A running job that produces neither is
// aborted with ErrIPCStallTimeout.
//
// Every observed advancement is ALSO relayed to onProgress, when the caller
// supplies one. That relay is what lets the producer's own stall watchdog see
// a native render: the daemon may omit the frame counter, but the output it is
// writing still proves the render is alive, and the queue-side last_frame_at
// is the one timestamp that watchdog reads. Without the relay a renderer that
// reports no milestones is indistinguishable from a dead one, so a healthy
// long render is cancelled at the watchdog's threshold.
func (c *IPCClient) requestRenderWithProgress(ctx context.Context, command uint32, payload []byte, jobIDs, outputs []string, onProgress func(RenderProgress)) (uint32, string, error) {
	submittedAt := time.Now()
	stallTimeout := c.stallTimeout
	if stallTimeout <= 0 {
		stallTimeout = DefaultStallTimeout
	}
	preparedMaxWait := c.preparedMaxWait
	if preparedMaxWait <= 0 {
		preparedMaxWait = 90 * time.Second
	}
	result := make(chan ipcRequestResult, 1)
	go func() {
		status, message, err := c.request(ctx, command, payload)
		result <- ipcRequestResult{status: status, message: message, err: err}
	}()
	lastProgress := time.Now()
	stamps := make([]outputStamp, len(outputs))
	states := make(map[string]string, len(jobIDs))
	preparedSince := make(map[string]time.Time, len(jobIDs))
	framesSeen := make(map[string]int64, len(jobIDs))
	framesTotal := make(map[string]int64, len(jobIDs))
	sawStatus := false
	running := false
	pollInterval := 2 * time.Second
	if stallTimeout < pollInterval {
		pollInterval = stallTimeout
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case response := <-result:
			return response.status, response.message, response.err
		case <-ctx.Done():
			return 0, "", fmt.Errorf("ipc render request ended: %w", ctx.Err())
		case now := <-ticker.C:
			progress := outputFilesChanged(outputs, stamps)
			running = false
			prepared := false
			terminal := false
			for _, jobID := range jobIDs {
				if strings.TrimSpace(jobID) == "" {
					continue
				}
				snapshot, ok := c.ipcJobState(ctx, jobID)
				if !ok {
					continue
				}
				sawStatus = true
				if states[jobID] != snapshot.state {
					states[jobID] = snapshot.state
					progress = true
				}
				// A newer frame counter is real progress even when the output file
				// has not grown yet (the encoder may be buffering). Older daemons
				// omit the field, so zero is indistinguishable from "not reported"
				// and must never count as advancement.
				if snapshot.framesTotal > framesTotal[jobID] {
					framesTotal[jobID] = snapshot.framesTotal
				}
				if snapshot.framesDone > framesSeen[jobID] {
					framesSeen[jobID] = snapshot.framesDone
					progress = true
				}
				if snapshot.state == "running" {
					running = true
				}
				if snapshot.state == "failed" {
					return 0, "", fmt.Errorf("%w: Chronon job %s entered failed state", ErrIPCStallTimeout, jobID)
				}
				if snapshot.state == "completed" {
					terminal = true
				}
				if snapshot.state == "prepared" {
					prepared = true
					if _, ok := preparedSince[jobID]; !ok {
						preparedSince[jobID] = now
					}
					if now.Sub(preparedSince[jobID]) >= preparedMaxWait {
						stalledIDs := make([]string, 0, len(preparedSince))
						for id, since := range preparedSince {
							if now.Sub(since) >= preparedMaxWait {
								stalledIDs = append(stalledIDs, id)
							}
						}
						sort.Strings(stalledIDs)
						last := states[jobID]
						if last == "" {
							last = snapshot.state
						}
						return 0, "", &PreparedStallError{
							JobIDs:      stalledIDs,
							Socket:      c.socketPath,
							SubmittedAt: submittedAt,
							Wait:        preparedMaxWait,
							LastState:   last,
							FramesDone:  framesSeen[jobID],
							FramesTotal: framesTotal[jobID],
						}
					}
				} else {
					delete(preparedSince, jobID)
				}
			}
			if progress {
				lastProgress = now
				relayIPCProgress(onProgress, jobIDs, framesSeen, framesTotal, now)
				continue
			}
			// A prepared job has its own hard admission deadline above. Every
			// repeated prepared snapshot used to reset lastProgress here forever.
			// Running jobs use the render stall window; unknown/legacy state uses
			// the same window because there is no stronger liveness signal.
			if running || terminal || (!sawStatus && !prepared) {
				if now.Sub(lastProgress) >= stallTimeout {
					return 0, "", fmt.Errorf("%w: job(s) %s made no observable progress for %s", ErrIPCStallTimeout, jobIDList(jobIDs), stallTimeout)
				}
			}
		}
	}
}

// relayIPCProgress forwards one observed advancement to the caller's progress
// sink. Counters the daemon did not report stay zero: the relay is a liveness
// signal, never an invented frame position.
func relayIPCProgress(onProgress func(RenderProgress), jobIDs []string, framesSeen, framesTotal map[string]int64, at time.Time) {
	if onProgress == nil {
		return
	}
	var done, total int64
	for _, jobID := range jobIDs {
		if framesSeen[jobID] > done {
			done = framesSeen[jobID]
		}
		if framesTotal[jobID] > total {
			total = framesTotal[jobID]
		}
	}
	onProgress(RenderProgress{FramesDone: done, FramesTotal: total, At: at})
}

// ipcJobSnapshot is the liveness projection of one GET_JOB_STATUS reply. The
// frame counters are optional on the wire: a daemon built before this field
// simply reports zero, which the watchdog treats as "not reported".
type ipcJobSnapshot struct {
	state       string
	framesDone  int64
	framesTotal int64
}

// parseIPCJobStatus decodes the reply body. It is a pure function so the frame
// counter contract is testable without a socket.
func parseIPCJobStatus(message string) (ipcJobSnapshot, bool) {
	var reply struct {
		State       string `json:"state"`
		FramesDone  int64  `json:"frames_done"`
		FramesTotal int64  `json:"frames_total"`
	}
	if err := json.Unmarshal([]byte(message), &reply); err != nil || reply.State == "" {
		return ipcJobSnapshot{}, false
	}
	return ipcJobSnapshot{
		state:       reply.State,
		framesDone:  reply.FramesDone,
		framesTotal: reply.FramesTotal,
	}, true
}

// ipcJobState reads one daemon lifecycle record on its own connection. A
// missing/expired job or an older daemon is not a stall signal: the err/ok
// result keeps that distinction available to the watchdog.
func (c *IPCClient) ipcJobState(ctx context.Context, jobID string) (ipcJobSnapshot, bool) {
	pollCtx, cancel := context.WithTimeout(ctx, ipcStatusPollTimeout)
	defer cancel()
	status, message, err := c.request(pollCtx, ipcCommandGetJobStatus, []byte(jobID))
	if err != nil || status != ipcStatusOk {
		return ipcJobSnapshot{}, false
	}
	return parseIPCJobStatus(message)
}

func jobIDList(jobIDs []string) string {
	ids := make([]string, 0, len(jobIDs))
	for _, id := range jobIDs {
		if strings.TrimSpace(id) != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "untracked"
	}
	return strings.Join(ids, ",")
}

// outputFilesChanged reports whether the bytes visible for any output changed.
// It includes the daemon's atomic-write sibling (output + ".chronon.tmp.*")
// because the final path does not exist until the mux is published.
func outputFilesChanged(paths []string, previous []outputStamp) bool {
	changed := false
	for i, path := range paths {
		if i >= len(previous) {
			break
		}
		current := outputStampFor(path)
		if current != previous[i] {
			previous[i] = current
			changed = true
		}
	}
	return changed
}

func outputStampFor(path string) outputStamp {
	if strings.TrimSpace(path) == "" {
		return outputStamp{}
	}
	var stamp outputStamp
	record := func(candidate string) {
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
		stamp.size += info.Size()
		if info.ModTime().After(stamp.modTime) {
			stamp.modTime = info.ModTime()
		}
		stamp.valid = true
	}
	record(path)
	if matches, err := filepath.Glob(path + ".chronon.tmp.*"); err == nil {
		for _, match := range matches {
			record(match)
		}
	}
	return stamp
}
