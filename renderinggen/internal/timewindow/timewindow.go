// Package timewindow owns the overflow-safe microsecond interval rules shared
// by the overlay validators and the editorial-layer admission gate. One rule,
// one implementation: start/duration spans must be non-negative, non-empty and
// must not overflow int64 when summed.
package timewindow

import "math"

// Span is a half-open microsecond interval [StartUS, StartUS+DurationUS).
type Span struct {
	StartUS    int64
	DurationUS int64
}

// Valid reports whether the span is non-negative, non-empty and cannot
// overflow int64 when its end is computed.
func (s Span) Valid() bool {
	return s.StartUS >= 0 && s.DurationUS > 0 && s.StartUS <= math.MaxInt64-s.DurationUS
}

// EndUS returns the exclusive end and true only when Valid.
func (s Span) EndUS() (int64, bool) {
	if !s.Valid() {
		return 0, false
	}
	return s.StartUS + s.DurationUS, true
}

// Contains reports whether inner lies fully inside outer. Both spans are
// assumed Valid; callers validate before comparing.
func Contains(outer, inner Span) bool {
	return inner.StartUS >= outer.StartUS &&
		inner.StartUS+inner.DurationUS <= outer.StartUS+outer.DurationUS
}

// FromMillis converts a legacy half-open millisecond interval
// [startMS, endMS) to a microsecond Span. It rejects negative starts,
// inverted/empty ranges and any endpoint whose microsecond projection would
// overflow int64.
func FromMillis(startMS, endMS int64) (Span, bool) {
	if startMS < 0 || endMS <= startMS || endMS > math.MaxInt64/1000 {
		return Span{}, false
	}
	return Span{StartUS: startMS * 1000, DurationUS: (endMS - startMS) * 1000}, true
}
