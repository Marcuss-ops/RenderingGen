// decode_mode.go owns the ONE decision about which decode gate an artifact
// receives: the complete decode, or the sampled three-pass decode.
//
// The decision used to be implicit in the policy: `sample` always paid three
// ffmpeg starts and three whole-file traversals, even for a nine-second clip
// where one complete decode is both cheaper AND stronger evidence (it proves
// every frame instead of three windows). The gate's cost is only proportional
// to what it must prove when the mode follows the artifact's duration.
//
// Measured on the worker image (1080p30 h264, static ffmpeg 7.0.2, median of 9
// interleaved runs, load average 9-20 on 24 vCPU):
//
//	duration   complete decode   sampled (3 passes)   winner
//	   9 s          727 ms              853 ms         full  -15%
//	  10 s          756 ms              850 ms         full  -11%
//	  11 s          626 ms              749 ms         full  -16%
//	  12 s          871 ms              913 ms         full   -5%
//	  13 s          906 ms              928 ms         full   -2%  (inside noise)
//	  14 s          925 ms              883 ms        sample  +5%  (inside noise)
//	  16 s         1103 ms              912 ms        sample -17%
//	  20 s         1180 ms              856 ms        sample -27%
//	  60 s         2862 ms             1189 ms        sample -58%
//
// The sign is stable below 12 s and from 16 s up; between 13 s and 14 s the
// medians cross inside the run-to-run spread (min/max bands overlap), so the
// threshold is placed at 10 s: a two-second margin below the ambiguous band.
// The two errors are not symmetric — at 10 s the sample is 11% slower, at 14 s
// a wrongly-chosen complete decode is only 5% slower — and the complete decode
// is the stronger verdict, so the margin errs toward it.
package media

import "time"

// DecodeMode names the decode gate an artifact receives.
type DecodeMode string

const (
	// DecodeModeFull is one complete reconstruction of the bitstream.
	DecodeModeFull DecodeMode = "full"
	// DecodeModeSampled is the three deterministic passes (whole-bitstream
	// keyframe traversal, head, tail) that escalate to a complete decode on
	// any doubt.
	DecodeModeSampled DecodeMode = "sampled"
)

// FullDecodeMaxDuration is the measured crossover below which one complete
// decode costs less than the three sampled passes. It is a property of the
// gate's implementation (three process starts dominate short artifacts), not a
// deployment knob: changing it requires re-running the benchmark above.
const FullDecodeMaxDuration = 10 * time.Second

// DecodeModeFor is the single place that decides the gate for an artifact.
// durationUS is the artifact's duration in microseconds; an unknown duration
// (<= 0) resolves to the sampled mode, which is what every artifact received
// before this decision existed and which never rejects on a sample verdict —
// so an unknown artifact keeps the budget behaviour instead of accidentally
// paying a complete decode for a long timeline.
func DecodeModeFor(durationUS int64) DecodeMode {
	if durationUS > 0 && durationUS <= int64(FullDecodeMaxDuration/time.Microsecond) {
		return DecodeModeFull
	}
	return DecodeModeSampled
}
