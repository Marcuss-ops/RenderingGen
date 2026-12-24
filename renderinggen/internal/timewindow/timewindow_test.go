package timewindow

import (
	"math"
	"testing"
)

func TestValidAndEndUS(t *testing.T) {
	cases := []struct {
		name      string
		span      Span
		wantValid bool
		wantEndUS int64
	}{
		{"valid", Span{10, 20}, true, 30},
		{"zero start ok", Span{0, 1}, true, 1},
		{"negative start", Span{-1, 5}, false, 0},
		{"zero duration", Span{0, 0}, false, 0},
		{"negative duration", Span{0, -1}, false, 0},
		{"max boundary ok", Span{math.MaxInt64 - 5, 5}, true, math.MaxInt64},
		{"overflow", Span{math.MaxInt64, 1}, false, 0},
	}
	for _, tc := range cases {
		if got := tc.span.Valid(); got != tc.wantValid {
			t.Errorf("%s: Valid() = %v, want %v", tc.name, got, tc.wantValid)
		}
		end, ok := tc.span.EndUS()
		if ok != tc.wantValid || end != tc.wantEndUS {
			t.Errorf("%s: EndUS() = (%d,%v), want (%d,%v)", tc.name, end, ok, tc.wantEndUS, tc.wantValid)
		}
	}
}

func TestFromMillis(t *testing.T) {
	cases := []struct {
		name      string
		start     int64
		end       int64
		wantOK    bool
		wantStart int64
		wantDur   int64
	}{
		{"valid", 10, 30, true, 10_000, 20_000},
		{"zero start", 0, 1, true, 0, 1_000},
		{"negative start", -1, 10, false, 0, 0},
		{"empty", 5, 5, false, 0, 0},
		{"inverted", 10, 5, false, 0, 0},
		{"max ok", math.MaxInt64/1000 - 1, math.MaxInt64 / 1000, true, (math.MaxInt64/1000 - 1) * 1000, 1_000},
		{"overflow end", 0, math.MaxInt64/1000 + 1, false, 0, 0},
	}
	for _, tc := range cases {
		span, ok := FromMillis(tc.start, tc.end)
		if ok != tc.wantOK || span.StartUS != tc.wantStart || span.DurationUS != tc.wantDur {
			t.Errorf("%s: FromMillis(%d,%d) = (%+v,%v), want start=%d dur=%d ok=%v",
				tc.name, tc.start, tc.end, span, ok, tc.wantStart, tc.wantDur, tc.wantOK)
		}
	}
}

func TestContains(t *testing.T) {
	outer := Span{100, 900}
	cases := []struct {
		name  string
		inner Span
		want  bool
	}{
		{"equal", Span{100, 900}, true},
		{"inside", Span{200, 100}, true},
		{"touches end", Span{900, 100}, true},
		{"starts before", Span{99, 10}, false},
		{"ends after", Span{999, 10}, false},
	}
	for _, tc := range cases {
		if got := Contains(outer, tc.inner); got != tc.want {
			t.Errorf("%s: Contains() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
