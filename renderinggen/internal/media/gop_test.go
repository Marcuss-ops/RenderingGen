package media

import (
	"context"
	"testing"
)

// TestClosedGOPProbeUncertifiableOnUnreadableInput locks the provenance
// contract: when the probe cannot observe a packet table at all (missing file,
// absent ffprobe, undecodable stream) it must report uncertifiable=true, so a
// deployment without a working probe is never indistinguishable from a
// renderer producing genuinely open GOPs. Both branches (ffprobe absent and
// ffprobe failing on an unreadable path) converge on the same verdict, so this
// assertion is environment-independent.
func TestClosedGOPProbeUncertifiableOnUnreadableInput(t *testing.T) {
	path := t.TempDir() + "/does-not-exist.mp4"
	closed, uncertifiable, interval := probeClosedGOP(context.Background(), path)
	if interval != 0 {
		t.Fatalf("keyframeInterval = %d for an unreadable input; want 0 (never a guessed interval)", interval)
	}
	if closed {
		t.Fatalf("closedGOP = true for an unreadable input")
	}
	if !uncertifiable {
		t.Fatalf("uncertifiable = false: an unobserved packet table must never be reported as a certified open-GOP verdict")
	}
}

func TestClosedGOPCadence(t *testing.T) {
	cases := []struct {
		name      string
		keyframes []bool
		want      bool
	}{
		{name: "uniform cadence from first packet", keyframes: flagsAt(120, 0, 30, 60, 90), want: true},
		{name: "single gop boundary is not a cadence", keyframes: flagsAt(120, 0, 30), want: false},
		{name: "does not start with keyframe", keyframes: flagsAt(120, 5, 35, 65), want: false},
		{name: "irregular scene-cut boundaries", keyframes: flagsAt(120, 0, 30, 61, 90), want: false},
		{name: "empty stream", keyframes: nil, want: false},
		{name: "jittered cadence", keyframes: flagsAt(120, 0, 29, 60, 91), want: false},
		// Short fused-batch windows (<= 2 canonical GOPs) expose only a cadence
		// prefix; the complete prefix is the artifact's GOP structure.
		{name: "single-keyframe clip within one GOP", keyframes: flagsAt(40, 0), want: true},
		{name: "single-keyframe clip longer than one GOP", keyframes: flagsAt(120, 0), want: false},
		{name: "short clip with one canonical interval", keyframes: flagsAt(60, 0, 48), want: true},
		{name: "short clip with a drifted interval", keyframes: flagsAt(60, 0, 30), want: false},
		{name: "long clip missing its later keyframes", keyframes: flagsAt(200, 0, 48), want: false},
		// Ticket 03 acceptance: the exact short-clip shapes that used to be
		// rejected because the old rule required three keyframes.
		{name: "24-frame 1s clip", keyframes: flagsAt(24, 0), want: true},
		{name: "48-frame 2s clip", keyframes: flagsAt(48, 0), want: true},
		{name: "96-frame 4s clip", keyframes: flagsAt(96, 0, 48), want: true},
		{name: "120-frame 5s clip", keyframes: flagsAt(120, 0, 48, 96), want: true},
		// A scene cut off the canonical grid, or a missing boundary, is not a
		// closed canonical GOP even when the clip is short.
		{name: "96-frame clip with scene cut at 30", keyframes: flagsAt(96, 0, 30, 78), want: false},
		{name: "96-frame clip missing the 48 boundary", keyframes: flagsAt(96, 0), want: false},
		{name: "every frame keyframe", keyframes: func() []bool {
			f := make([]bool, 30)
			for i := range f {
				f[i] = true
			}
			return f
		}(), want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := closedGOPPositionsCadence(positionsOf(tc.keyframes), len(tc.keyframes)); got != tc.want {
				t.Fatalf("closedGOPPositionsCadence = %v, want %v", got, tc.want)
			}
		})
	}
}

// flagsAt builds a keyframe flag slice of length n with keyframes at the
// given positions.
func flagsAt(n int, positions ...int) []bool {
	flags := make([]bool, n)
	for _, p := range positions {
		if p >= 0 && p < n {
			flags[p] = true
		}
	}
	return flags
}

// positionsOf projects a packet-flag slice onto keyframe indices. It lives in
// the test because the streaming probe (the only production caller) collects
// positions directly and never builds a flag slice.
func positionsOf(flags []bool) []int {
	positions := make([]int, 0, 8)
	for i, kf := range flags {
		if kf {
			positions = append(positions, i)
		}
	}
	return positions
}
