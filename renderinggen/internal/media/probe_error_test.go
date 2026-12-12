package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeFFprobe installs a shell script as the ffprobe binary. The probe tests
// need a process that can be killed, time out or reject its input; a real
// ffprobe cannot produce those verdicts on demand.
func fakeFFprobe(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "ffprobe")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}
	Configure(Binaries{FFprobe: script})
	t.Cleanup(func() { Configure(Binaries{}) })
}

func requireProbeKind(t *testing.T, err error, want ProbeFailureKind) *ProbeError {
	t.Helper()
	var probeErr *ProbeError
	if !errors.As(err, &probeErr) {
		t.Fatalf("error = %v, want a *ProbeError", err)
	}
	if probeErr.Kind != want {
		t.Fatalf("kind = %s, want %s (error: %v)", probeErr.Kind, want, err)
	}
	return probeErr
}

// TestProbeFileClassifiesASignaledProbe pins the 2026-12-08 v6 failure: a
// SIGKILLed ffprobe measured nothing about the artifact, so the probe must
// report a host failure instead of an invalid output.
func TestProbeFileClassifiesASignaledProbe(t *testing.T) {
	fakeFFprobe(t, "kill -9 $$")
	_, err := ProbeFile(context.Background(), "ignored.mp4")
	probeErr := requireProbeKind(t, err, ProbeFailureKilled)
	if !probeErr.Environment() {
		t.Fatal("a SIGKILLed probe describes the host, not the artifact")
	}
}

func TestProbeFileClassifiesADeadline(t *testing.T) {
	fakeFFprobe(t, "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := ProbeFile(ctx, "ignored.mp4")
	probeErr := requireProbeKind(t, err, ProbeFailureTimeout)
	if !probeErr.Environment() {
		t.Fatal("a timed-out probe describes the host, not the artifact")
	}
}

func TestProbeFileClassifiesACancel(t *testing.T) {
	fakeFFprobe(t, "sleep 5")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ProbeFile(ctx, "ignored.mp4")
	probeErr := requireProbeKind(t, err, ProbeFailureCanceled)
	if !probeErr.Environment() {
		t.Fatal("a cancelled probe describes the host, not the artifact")
	}
}

func TestProbeFileClassifiesAnArtifactRejection(t *testing.T) {
	fakeFFprobe(t, "echo 'invalid data' >&2; exit 1")
	_, err := ProbeFile(context.Background(), "ignored.mp4")
	probeErr := requireProbeKind(t, err, ProbeFailureFailed)
	if probeErr.Environment() {
		t.Fatal("a rejected input is an artifact verdict, not a host failure")
	}
}

// TestProbeFileFailsWhenTheCountFallbackIsKilled pins the silent-zero bug: a
// -count_frames scan that dies must fail the probe, not return a certified
// artifact with FrameCount=0 that the completion gate rejects later with no
// trace of the cause.
func TestProbeFileFailsWhenTheCountFallbackIsKilled(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "ffprobe")
	body := `#!/bin/sh
case "$*" in
  *-count_frames*)
    kill -9 $$
    ;;
  *-show_packets*)
    printf '%s' '{"packets":[]}'
    exit 0
    ;;
esac
printf '%s' '{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,"pix_fmt":"yuv420p","r_frame_rate":"24/1","time_base":"1/24","sample_aspect_ratio":"1:1","nb_frames":"0"}],"format":{"format_name":"mp4","duration":"5.000000"},"frames":[{"key_frame":1,"stream_index":0}]}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}
	Configure(Binaries{FFprobe: script})
	t.Cleanup(func() { Configure(Binaries{}) })

	_, err := ProbeFile(context.Background(), "ignored.mp4")
	requireProbeKind(t, err, ProbeFailureKilled)
}
