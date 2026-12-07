package media

import (
	"testing"
	"time"
)

// TestDecodeModeForIsTheSingleDecisionPoint pins the decision at every edge of
// the measured threshold: the boundary belongs to `full` (one complete decode
// is the stronger verdict and, below the crossover, the cheaper one), one
// microsecond later is already `sampled`, and an unknown duration keeps the
// budget mode rather than risking a complete decode of a long timeline.
func TestDecodeModeForIsTheSingleDecisionPoint(t *testing.T) {
	thresholdUS := int64(FullDecodeMaxDuration / time.Microsecond)
	cases := []struct {
		name       string
		durationUS int64
		want       DecodeMode
	}{
		{"unknown duration", 0, DecodeModeSampled},
		{"negative duration (corrupt receipt)", -1, DecodeModeSampled},
		{"one microsecond", 1, DecodeModeFull},
		{"nine seconds", 9 * 1_000_000, DecodeModeFull},
		{"threshold minus one microsecond", thresholdUS - 1, DecodeModeFull},
		{"threshold", thresholdUS, DecodeModeFull},
		{"threshold plus one microsecond", thresholdUS + 1, DecodeModeSampled},
		{"twenty seconds", 20 * 1_000_000, DecodeModeSampled},
		{"one hour", 3600 * 1_000_000, DecodeModeSampled},
		// A receipt claiming an absurd duration must not wrap into the short
		// class through a multiplication overflow.
		{"max int64 microseconds", 1<<63 - 1, DecodeModeSampled},
	}
	for _, tc := range cases {
		if got := DecodeModeFor(tc.durationUS); got != tc.want {
			t.Errorf("%s (durationUS=%d): mode = %q, want %q", tc.name, tc.durationUS, got, tc.want)
		}
	}
}

// TestFullDecodeMaxDurationIsTheMeasuredCrossover keeps the threshold tied to
// the benchmark that justified it: the ticket's evidence measured the complete
// decode cheaper at 9-11 s and the sampled gate cheaper from 16 s up, with the
// ambiguous band at 13-14 s. A threshold outside the unambiguous range would
// silently contradict that evidence.
func TestFullDecodeMaxDurationIsTheMeasuredCrossover(t *testing.T) {
	if FullDecodeMaxDuration > 12*time.Second {
		t.Fatalf("threshold %s reaches into the ambiguous 13-14s band", FullDecodeMaxDuration)
	}
	if FullDecodeMaxDuration < 5*time.Second {
		t.Fatalf("threshold %s leaves most of the measured full-decode class on the sampled gate", FullDecodeMaxDuration)
	}
}
