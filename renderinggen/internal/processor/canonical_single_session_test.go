package processor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
)

// TestDirectCanonicalX264SessionPaysNoPostPass pins ticket 17's acceptance
// contract for the single-session lane: a renderer session that already emits
// the canonical x264 avcC and publishes a passing receipt describing those
// exact bytes has its output accepted with ONE encode and zero post-pass work.
// The ffmpeg binary is wrapped with an invocation marker so any post-pass
// encode or remux is observable even if the bytes stayed identical.
func TestDirectCanonicalX264SessionPaysNoPostPass(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	realFFmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	absFFmpeg, err := filepath.Abs(realFFmpeg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "ffmpeg-postpass-invoked")
	wrapper := filepath.Join(dir, "pinned-ffmpeg")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + marker + "\n" +
		"exec " + absFFmpeg + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Emulate the direct canonical x264 session output: one encode using the
	// certified recipe, then the renderer receipt certifying those bytes.
	output := filepath.Join(dir, "direct-canonical.mp4")
	profile, err := media.ResolveProfile(media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatal(err)
	}
	direct := exec.Command(absFFmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=1920x1080:rate=24",
		"-frames:v", "48",
		"-fps_mode", "cfr", "-r", "24/1",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-refs", "1",
		"-profile:v", "high", "-level:v", "4.0", "-pix_fmt", "yuv420p",
		"-g", "48", "-bf", "0", "-sc_threshold", "0",
		"-x264-params", "scenecut=0:open-gop=0:keyint=48:min-keyint=48",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-video_track_timescale", "90000", "-movflags", "+faststart",
		"-an", output,
	)
	if out, err := direct.CombinedOutput(); err != nil {
		t.Fatalf("generate direct canonical fixture: %v: %s", err, out)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	receipt := chronon.MediaReceipt{Schema: "chronon3d.render-receipt.v1"}
	receipt.Verification.Status = "pass"
	receipt.Output.SHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	receipt.Output.Bytes = info.Size()
	receipt.Media.CodecConfigSHA256 = profile.CodecConfigSHA256
	data, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output+chronon.MediaReceiptSuffix, data, 0o644); err != nil {
		t.Fatal(err)
	}

	media.Configure(media.Binaries{FFmpeg: wrapper})
	t.Cleanup(func() { media.Configure(media.Binaries{}) })

	result, err := canonicalizeOutputMP4Result(context.Background(), output, media.ProfileVeloxOverlayVideoOnlyV3, "")
	if err != nil {
		t.Fatalf("canonicalize: %v", err)
	}
	if result.Outcome != canonicalOutcomePassthroughReceipt {
		t.Fatalf("outcome = %q, want passthrough_receipt", result.Outcome)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("the post-pass invoked ffmpeg despite a certifying render receipt (stat err=%v)", err)
	}
}
