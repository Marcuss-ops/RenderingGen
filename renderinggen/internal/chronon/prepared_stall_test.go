package chronon

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type preparedStallLane struct{ calls atomic.Int64 }

func (l *preparedStallLane) Render(context.Context, RenderRequest) error {
	l.calls.Add(1)
	return &PreparedStallError{
		JobIDs:      []string{"job-1"},
		Socket:      "/tmp/chronon-stalled.sock",
		SubmittedAt: time.Unix(0, 0).UTC(),
		Wait:        90 * time.Second,
		LastState:   "prepared",
	}
}

func TestPreparedStallErrorCarriesEndpointAndBothClasses(t *testing.T) {
	err := &PreparedStallError{JobIDs: []string{"job-1", "job-2"}, Socket: "/tmp/s", Wait: time.Second}
	msg := err.Error()
	for _, want := range []string{"job-1,job-2", "/tmp/s", "prepared"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q does not contain %q", msg, want)
		}
	}
	if !errors.Is(err, ErrIPCPreparedStall) || !errors.Is(err, ErrIPCStallTimeout) {
		t.Fatalf("error classes missing: %v", err)
	}
}

// SL-03: a prepared stall must withdraw the offending socket from routing, and
// a later attestation (SetLaneHealthy(true)) must be required to re-admit it.
func TestPreparedStallQuarantinesSocket(t *testing.T) {
	stalled := &preparedStallLane{}
	healthy := &recordingLane{id: 1}
	spread := spreadAcrossLanes([]Renderer{stalled, healthy}).(*spreadRenderer)

	if err := spread.Render(context.Background(), RenderRequest{}); !errors.Is(err, ErrIPCPreparedStall) {
		t.Fatalf("render err = %v, want ErrIPCPreparedStall", err)
	}
	if health := spread.LaneHealth(); health[0] {
		t.Fatalf("stalled lane was not quarantined: %v", health)
	}

	before := stalled.calls.Load()
	for i := 0; i < 3; i++ {
		if err := spread.Render(context.Background(), RenderRequest{}); err != nil {
			t.Fatalf("render after quarantine: %v", err)
		}
	}
	if got := stalled.calls.Load(); got != before {
		t.Fatalf("quarantined lane received %d extra renders", got-before)
	}

	// A fresh probe re-admits the endpoint; this is the only recovery path.
	spread.SetLaneHealthy(0, true)
	if err := spread.Render(context.Background(), RenderRequest{}); !errors.Is(err, ErrIPCPreparedStall) {
		t.Fatalf("re-admitted lane err = %v, want the prepared stall again", err)
	}
}
