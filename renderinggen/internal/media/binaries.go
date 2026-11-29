// binaries.go owns the single resolution point for the external tools the media
// certification invokes.
//
// Why it exists. The probe, the closed-GOP scan and the visibility check each
// hardcoded the bare command names "ffprobe" and "ffmpeg" at their exec call
// sites. That made the tool choice invisible: a host or image that ships a
// different build (a static ffmpeg, a wrapper script, a pinned version under
// /opt) could not be pointed at without editing three files, and a test could
// not substitute a fake binary without a PATH trick. The worker configuration
// now carries media.ffprobe_binary / media.ffmpeg_binary, and it installs them
// here once at startup.
//
// The default is the historical bare name, so an unconfigured process (every
// existing test, and any caller that never calls Configure) keeps the exact
// PATH-lookup behaviour it had before.
package media

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync/atomic"
)

// Default tool command names, used when nothing is configured.
const (
	DefaultFFprobeBinary = "ffprobe"
	DefaultFFmpegBinary  = "ffmpeg"
)

// Binaries names the external certification tools.
type Binaries struct {
	FFprobe string
	FFmpeg  string
}

// configuredBinaries holds the package-wide tool paths. The certification path
// runs on the post-render pool, i.e. concurrently with other finalizers, so the
// value is read atomically and only ever replaced wholesale.
var configuredBinaries atomic.Value

// Configure installs the process-wide tool paths. An empty field keeps the
// default for that tool, so a caller only has to name what it overrides.
func Configure(b Binaries) {
	if strings.TrimSpace(b.FFprobe) == "" {
		b.FFprobe = DefaultFFprobeBinary
	}
	if strings.TrimSpace(b.FFmpeg) == "" {
		b.FFmpeg = DefaultFFmpegBinary
	}
	configuredBinaries.Store(b)
}

// FFprobeBinary returns the command the probe/scan paths must exec.
//
// It is exported because the CANONICAL ENCODE lives in internal/processor, and
// that pass is the one whose avcC identity the profiles pin: a deployment that
// configures media.ffmpeg_binary to a specific build must have the certified
// encode run THAT build, not whatever `ffmpeg` happens to be on PATH. Before
// this was exported the processor hardcoded "ffmpeg" twice, so the pinning seam
// silently did not cover the only pass that produces a certified artifact.
func FFprobeBinary() string {
	if b, ok := configuredBinaries.Load().(Binaries); ok && b.FFprobe != "" {
		return b.FFprobe
	}
	return DefaultFFprobeBinary
}

// FFmpegBinary returns the command the decode/visibility/canonical-encode
// paths must exec.
func FFmpegBinary() string {
	if b, ok := configuredBinaries.Load().(Binaries); ok && b.FFmpeg != "" {
		return b.FFmpeg
	}
	return DefaultFFmpegBinary
}

// ToolchainIdentity names the build of the resolved ffmpeg binary, for the
// error paths that must distinguish "the encoder drifted" from "the contract
// changed".
//
// The avcC (SPS/PPS) fingerprint is the one profile dimension whose mismatch is
// ambiguous on its face: a certified constant, a changed encoder recipe and a
// different ffmpeg build all report the same `SPS/PPS fingerprint` message, and
// the audit that prompted this helper could not tell them apart. The first
// `-version` line carries the packager's build identity (`7.0.2-static`,
// `6.1.1-3ubuntu5`), which is what separates the two.
//
// It runs only on a rejection path (never per render) and returns the binary
// name alone when the tool cannot be executed, so a diagnostic can never become
// a new failure mode.
func ToolchainIdentity(ctx context.Context) string {
	binary := FFmpegBinary()
	out, err := exec.CommandContext(ctx, binary, "-version").Output()
	if err != nil {
		return binary
	}
	for _, line := range strings.Split(string(out), "\n") {
		if version := strings.TrimSpace(line); version != "" {
			return fmt.Sprintf("%s (%s)", version, binary)
		}
	}
	return binary
}
