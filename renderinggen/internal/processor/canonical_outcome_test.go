package processor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
)

func writeCanonicalFixture(t *testing.T, path string) {
	t.Helper()
	cmd := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=1920x1080:rate=24",
		"-frames:v", "48",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-refs", "1",
		"-profile:v", "high", "-level:v", "4.0", "-pix_fmt", "yuv420p",
		"-g", "48", "-bf", "0", "-sc_threshold", "0",
		"-x264-params", "scenecut=0:open-gop=0:keyint=48:min-keyint=48",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-video_track_timescale", "90000", "-movflags", "+faststart", "-an",
		path,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate canonical fixture: %v: %s", err, out)
	}
}

// TestCanonicalizeOutcomeIsTypedAndSeparated pins ticket 20: every examined
// artifact reports exactly one typed outcome, for the four success paths and
// for a failure, and a declined remux followed by a successful x264 encode is
// counted as encode_x264 WITH its fallback cause.
func TestCanonicalizeOutcomeIsTypedAndSeparated(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	ctx := context.Background()
	dir := t.TempDir()

	canonical := filepath.Join(dir, "canonical.mp4")
	writeCanonicalFixture(t, canonical)
	profile, err := media.ResolveProfile(media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatal(err)
	}

	// passthrough_receipt: a passing receipt certifies the canonical avcC and
	// the exact bytes.
	withReceipt := filepath.Join(dir, "receipt.mp4")
	copyFile(t, canonical, withReceipt)
	info, err := os.Stat(withReceipt)
	if err != nil {
		t.Fatal(err)
	}
	receipt := chronon.MediaReceipt{Schema: "chronon3d.render-receipt.v1"}
	receipt.Verification.Status = "pass"
	receipt.Output.SHA256 = strings.Repeat("a", 64)
	receipt.Output.Bytes = info.Size()
	receipt.Media.CodecConfigSHA256 = profile.CodecConfigSHA256
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(withReceipt+chronon.MediaReceiptSuffix, data, 0o644); err != nil {
		t.Fatal(err)
	}

	// passthrough_probe: no receipt, but the bytes already satisfy V3.
	noReceipt := filepath.Join(dir, "probe.mp4")
	copyFile(t, canonical, noReceipt)

	// remux_copy: canonical avcC with the muxer's 1/12288 track timebase.
	remuxCopy := filepath.Join(dir, "remux.mp4")
	remux := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-i", canonical, "-map", "0:v:0", "-an", "-c", "copy",
		"-video_track_timescale", "12288", remuxCopy)
	if out, err := remux.CombinedOutput(); err != nil {
		t.Fatalf("make remux fixture: %v: %s", err, out)
	}

	// encode_x264: non-canonical avcC.
	encoded := filepath.Join(dir, "encode.mp4")
	writeNonCanonicalMP4(t, encoded, 48)

	// fallback cause: the same canonical avcC but a 24-frame GOP cadence, which
	// packet copy cannot repair. The remux is attempted and declined, then the
	// canonical x264 encode rewrites the GOP to 48.
	fallback := filepath.Join(dir, "fallback.mp4")
	gopShift := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=1920x1080:rate=24",
		"-frames:v", "96",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-refs", "1",
		"-profile:v", "high", "-level:v", "4.0", "-pix_fmt", "yuv420p",
		"-g", "24", "-bf", "0", "-sc_threshold", "0",
		"-x264-params", "scenecut=0:open-gop=0:keyint=24:min-keyint=24",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-video_track_timescale", "90000", "-movflags", "+faststart", "-an",
		fallback,
	)
	if out, err := gopShift.CombinedOutput(); err != nil {
		t.Fatalf("make fallback fixture: %v: %s", err, out)
	}

	cases := []struct {
		name         string
		path         string
		profileID    string
		wantOutcome  canonicalOutcome
		wantFallback string
		wantErr      bool
	}{
		{name: "passthrough_receipt", path: withReceipt, profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantOutcome: canonicalOutcomePassthroughReceipt},
		{name: "passthrough_probe", path: noReceipt, profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantOutcome: canonicalOutcomePassthroughProbe},
		{name: "remux_copy", path: remuxCopy, profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantOutcome: canonicalOutcomeRemuxCopy},
		{name: "encode_x264", path: encoded, profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantOutcome: canonicalOutcomeEncodeX264},
		{name: "fallback_encode", path: fallback, profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantOutcome: canonicalOutcomeEncodeX264, wantFallback: canonicalFallbackRemuxDeclined},
		{name: "failure", path: filepath.Join(dir, "missing.mp4"), profileID: media.ProfileVeloxOverlayVideoOnlyV3, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := canonicalizeOutputMP4Result(ctx, tc.path, tc.profileID, "")
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("canonicalize: %v", err)
			}
			if result.Outcome != tc.wantOutcome {
				t.Fatalf("outcome = %q, want %q", result.Outcome, tc.wantOutcome)
			}
			if result.FallbackCause != tc.wantFallback {
				t.Fatalf("fallback cause = %q, want %q", result.FallbackCause, tc.wantFallback)
			}
		})
	}
}

// TestCanonicalizeOutcomeMetricsReportEveryArtifact pins the denominator rule:
// the pass records a counter for every examined artifact (including the ones
// already final), and separates the remux wall from the encode wall while
// keeping the historical total wall semantics.
func TestCanonicalizeOutcomeMetricsReportEveryArtifact(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	ctx := context.Background()
	proc, _, _ := newProcessor(t)
	dir := t.TempDir()

	canonical := filepath.Join(dir, "canonical-metrics.mp4")
	writeCanonicalFixture(t, canonical)
	noReceipt := filepath.Join(dir, "probe-metrics.mp4")
	copyFile(t, canonical, noReceipt)
	encoded := filepath.Join(dir, "encode-metrics.mp4")
	writeNonCanonicalMP4(t, encoded, 48)

	metrics := map[string]float64{}
	changed, err := proc.canonicalizeOutputPaths(ctx, "outcome-metrics", []string{noReceipt, encoded}, metrics, media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatalf("canonicalize: %v", err)
	}
	if !changed {
		t.Fatal("expected the non-canonical artifact to change")
	}
	if got := metrics[metricnames.CanonicalizePassthroughProbeCount]; got != 1 {
		t.Fatalf("%s = %v, want 1", metricnames.CanonicalizePassthroughProbeCount, got)
	}
	if got := metrics[metricnames.CanonicalizeEncodeX264Count]; got != 1 {
		t.Fatalf("%s = %v, want 1", metricnames.CanonicalizeEncodeX264Count, got)
	}
	if got := metrics[metricnames.CanonicalizeRemuxCopyCount]; got != 0 {
		t.Fatalf("%s = %v, want 0", metricnames.CanonicalizeRemuxCopyCount, got)
	}
	if metrics[metricnames.CanonicalizePassthroughProbeMS] < 0 {
		t.Fatal("passthrough wall must be non-negative")
	}
	if metrics[metricnames.CanonicalizeEncodeX264MS] <= 0 {
		t.Fatalf("%s = %v, want positive", metricnames.CanonicalizeEncodeX264MS, metrics[metricnames.CanonicalizeEncodeX264MS])
	}
	if metrics[metricnames.CanonicalizeOverlayMS] <= 0 {
		t.Fatalf("legacy total wall must stay recorded: %v", metrics[metricnames.CanonicalizeOverlayMS])
	}
}

// TestRequiredExtradataForcesCanonicalOverAllowlistedNVENC pins the per-request
// lock used by ticket 16: even when the worker allowlists a recertified NVENC
// avcC, an episode that requires the canonical x264 identity must rewrite it.
func TestRequiredExtradataForcesCanonicalOverAllowlistedNVENC(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	ctx := context.Background()
	dir := t.TempDir()
	output := filepath.Join(dir, "nvenc-locked.mp4")
	generate := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=1920x1080:rate=24",
		"-frames:v", "48",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-refs", "2",
		"-profile:v", "high", "-level:v", "4.0", "-pix_fmt", "yuv420p",
		"-g", "48", "-bf", "0", "-sc_threshold", "0",
		"-x264-params", "scenecut=0:open-gop=0:keyint=48:min-keyint=48",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-video_track_timescale", "90000", "-movflags", "+faststart", "-an",
		output,
	)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate NVENC-shaped fixture: %v: %s", err, out)
	}
	before, err := media.ProbeFile(ctx, output)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := media.ResolveProfile(media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatal(err)
	}
	// Allowlisted, no requirement: the native bytes pass untouched.
	result, err := canonicalizeOutputMP4Result(ctx, output, media.ProfileVeloxOverlayVideoOnlyV3, "", before.CodecConfigSHA256)
	if err != nil {
		t.Fatalf("allowlisted pass: %v", err)
	}
	if result.Outcome == canonicalOutcomeEncodeX264 {
		t.Fatal("allowlisted NVENC bytes were re-encoded without a required identity")
	}
	// The same bytes with the canonical identity required must be rewritten.
	result, err = canonicalizeOutputMP4Result(ctx, output, media.ProfileVeloxOverlayVideoOnlyV3, profile.CodecConfigSHA256, before.CodecConfigSHA256)
	if err != nil {
		t.Fatalf("required canonical pass: %v", err)
	}
	if result.Outcome != canonicalOutcomeEncodeX264 {
		t.Fatalf("outcome = %q, want encode_x264 under a required canonical identity", result.Outcome)
	}
	after, err := media.ProbeFile(ctx, output)
	if err != nil {
		t.Fatal(err)
	}
	if after.CodecConfigSHA256 != profile.CodecConfigSHA256 {
		t.Fatalf("avcC = %q, want required %q", after.CodecConfigSHA256, profile.CodecConfigSHA256)
	}
}
