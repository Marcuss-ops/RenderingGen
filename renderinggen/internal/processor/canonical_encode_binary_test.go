package processor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
)

// TestCanonicalEncodeUsesTheConfiguredFFmpegBinary is the regression gate for
// the pinning seam on the canonical pass.
//
// media.Configure exists so a deployment can name the exact ffmpeg build whose
// bytes the profile constants certify. The canonical encoder ignored it and
// hardcoded "ffmpeg", so configuring a pinned build changed the probe, the
// closed-GOP scan and the decode gate but NOT the one encode that emits the
// avcC (SPS/PPS) every profile pins. The test wraps the real ffmpeg in a script
// that marks itself as invoked: a green run proves the certified pass executes
// the configured binary, and therefore that pinning a build actually pins the
// fingerprint.
func TestCanonicalEncodeUsesTheConfiguredFFmpegBinary(t *testing.T) {
	realFFmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	absFFmpeg, err := filepath.Abs(realFFmpeg)
	if err != nil {
		t.Fatalf("resolve ffmpeg path: %v", err)
	}

	dir := t.TempDir()
	marker := filepath.Join(dir, "ffmpeg-invoked")
	wrapper := filepath.Join(dir, "pinned-ffmpeg")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + marker + "\n" +
		"exec " + absFFmpeg + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}

	media.Configure(media.Binaries{FFmpeg: wrapper})
	t.Cleanup(func() { media.Configure(media.Binaries{}) })

	ctx := context.Background()
	output := filepath.Join(dir, "overlay.mp4")
	generate := exec.Command(absFFmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=size=1920x1080:rate=24",
		"-frames:v", "48",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "30",
		"-bf", "2", "-g", "24",
		"-video_track_timescale", "12288",
		output,
	)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate non-canonical fixture: %v: %s", err, out)
	}

	changed, err := canonicalizeOutputMP4(ctx, output, media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatalf("canonicalizeOutputMP4: %v", err)
	}
	if !changed {
		t.Fatal("non-canonical fixture was not re-encoded")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the canonical encode did not run the configured ffmpeg binary: %v", err)
	}

	profile, err := media.ResolveProfile(media.ProfileVeloxOverlayVideoOnlyV3)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := media.ProbeFile(ctx, output)
	if err != nil {
		t.Fatalf("probe canonical output: %v", err)
	}
	if !profile.AcceptsCodecConfig(probe.CodecConfigSHA256) {
		t.Fatalf("canonical avcC = %s, want the certified identity", probe.CodecConfigSHA256)
	}
}

// TestToolchainIdentityNamesTheBuild pins the diagnostic contract: the identity
// names the binary that produced the bytes, because the avcC rejection message
// is otherwise unattributable.
func TestToolchainIdentityNamesTheBuild(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake-ffmpeg")
	script := "#!/bin/sh\necho 'ffmpeg version 0.0.0-test-build'\necho 'configuration: --enable-libx264'\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}

	media.Configure(media.Binaries{FFmpeg: fake})
	t.Cleanup(func() { media.Configure(media.Binaries{}) })

	got := media.ToolchainIdentity(context.Background())
	want := "ffmpeg version 0.0.0-test-build (" + fake + ")"
	if got != want {
		t.Fatalf("ToolchainIdentity() = %q, want %q", got, want)
	}
}
