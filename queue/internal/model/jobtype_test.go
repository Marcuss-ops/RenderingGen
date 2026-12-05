package model

import "testing"

// TestNormalizeJobType pins the one default and the rejection rule every
// backend shares. The vocabulary itself is pinned by queue/client's
// IsKnownJobType; this test covers the policy on top of it.
func TestNormalizeJobType(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to render segment", in: "", want: JobTypeRenderSegment},
		{name: "render segment passes", in: JobTypeRenderSegment, want: JobTypeRenderSegment},
		{name: "prepare passes", in: JobTypeRenderPrepare, want: JobTypeRenderPrepare},
		{name: "overlay prepare passes", in: JobTypeOverlayPrepare, want: JobTypeOverlayPrepare},
		{name: "overlay render passes", in: JobTypeOverlayRender, want: JobTypeOverlayRender},
		{name: "overlay import passes", in: JobTypeOverlayImport, want: JobTypeOverlayImport},
		{name: "unknown is rejected", in: "nope", wantErr: true},
		{name: "whitespace is not silently normalized", in: " render_segment ", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeJobType(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeJobType(%q) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeJobType(%q): %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeJobType(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
