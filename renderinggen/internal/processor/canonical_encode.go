// canonical_encode.go owns the RECIPE of the canonical output: the exact
// ffmpeg argument list and the atomic single-artifact rewrite. Policy lives in
// canonical_profile.go and receipt verification in canonical_receipt.go; this
// file must not acquire either decision.
package processor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/hashio"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
)

// ErrCanonicalProfileRejected marks deterministic rejection of bytes emitted
// for a declared canonical profile. Retrying the unchanged render under the
// same Chronon job ID cannot repair a profile violation and can mask this
// diagnostic with Chronon's duplicate-completed-job response.
var ErrCanonicalProfileRejected = errors.New("processor: canonical output rejected by profile")

// canonicalOutputFFmpegArgs is the exact canonical encoder recipe. The avcC
// identity depends on every one of these settings, not just profile/level:
// refs, B-frames, scene-cut/keyint behaviour and the VUI colour tags all land
// in the parameter sets. Do not reorder or "simplify" this list without
// re-certifying CanonicalVideoExtradataSHA256.
//
// keepAudio copies the source audio track untouched. The audio mapping does not
// change the video parameter sets, so the same recipe certifies both the
// video-only V3 overlay and the assembly-ready V1 clip (which keeps its audio).
//
// fpsNum/fpsDen are REQUIRED: the canonical profile is a property of the
// emitted bytes, not of the source. The previous passthrough preserved a 25 fps
// source and the profile gate rejected the artifact after the render (live
// clip.render failure: fps=25/1, want 24/1).
func canonicalOutputFFmpegArgs(input, output string, keepAudio bool, fpsNum, fpsDen int) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-map", "0:v:0",
	}
	if keepAudio {
		args = append(args, "-map", "0:a:0?", "-c:a", "copy")
	} else {
		args = append(args, "-an", "-sn", "-dn")
	}
	args = append(args,
		// Emit the profile cadence, not the source cadence. CFR duplicates or
		// drops frames exactly as the assembly contract requires; passthrough
		// let a 25 fps source reach the profile gate and fail after the render.
		"-fps_mode", "cfr",
		"-r", fmt.Sprintf("%d/%d", fpsNum, fpsDen),
	)
	return append(args,
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "23",
		"-refs", "1",
		"-profile:v", "high",
		"-level:v", "4.0",
		"-pix_fmt", "yuv420p",
		"-g", "48",
		"-bf", "0",
		"-sc_threshold", "0",
		"-x264-params", "scenecut=0:open-gop=0:keyint=48:min-keyint=48",
		"-colorspace", "bt709",
		"-color_primaries", "bt709",
		"-color_trc", "bt709",
		"-color_range", "tv",
		"-video_track_timescale", "90000",
		"-movflags", "+faststart",
		output,
	)
}

// canonicalizeOutputMP4 rewrites one artifact to the canonical stream of the
// requested profile. It is idempotent: an artifact that already satisfies the
// profile — including a native artifact whose avcC is in the explicit NVENC
// recertification allowlist — is left untouched, so a retry after
// canonicalization does not re-encode (and re-hash) it.
//
// The rewrite is atomic: ffmpeg writes a sibling temp file, the temp file is
// probed and certified, and only then is it renamed over the artifact. A
// failed encode therefore leaves the original bytes untouched, and no other
// process can observe a half-written MP4.
// canonicalOutcome is the typed result of one canonicalization attempt. It
// replaces the ambiguous boolean that used to mean both "remuxed" and
// "re-encoded" (ticket 20): the caller can now count passthrough, remux and
// encode separately, including the artifacts that were already final.
type canonicalOutcome string

const (
	canonicalOutcomePassthroughReceipt canonicalOutcome = "passthrough_receipt"
	canonicalOutcomePassthroughProbe   canonicalOutcome = "passthrough_probe"
	canonicalOutcomeRemuxCopy          canonicalOutcome = "remux_copy"
	canonicalOutcomeEncodeX264         canonicalOutcome = "encode_x264"
)

func (o canonicalOutcome) changed() bool {
	return o == canonicalOutcomeRemuxCopy || o == canonicalOutcomeEncodeX264
}

// canonicalPassResult pairs the outcome with the fallback cause, so a remux
// that was attempted and declined before the x264 encode is observable without
// conflating the attempt with the final result.
type canonicalPassResult struct {
	Outcome       canonicalOutcome
	FallbackCause string
}

// canonicalFallbackRemuxDeclined names the only fallback path the canonical
// pass has today: the packet-copy remux was attempted and rejected, then the
// x264 encode produced the final bytes.
const canonicalFallbackRemuxDeclined = "remux_declined"

// canonicalizeOutputMP4 keeps the historical boolean signature for existing
// callers and tests; the implementation reports the typed outcome.
func canonicalizeOutputMP4(ctx context.Context, path, profileID string, acceptedCodecConfig ...string) (bool, error) {
	result, err := canonicalizeOutputMP4Result(ctx, path, profileID, "", acceptedCodecConfig...)
	if err != nil {
		return false, err
	}
	return result.Outcome.changed(), nil
}

// canonicalizeOutputMP4Result rewrites one artifact to the canonical stream of
// the requested profile and reports WHAT it did. When requiredExtradata is
// non-empty the emitted bytes MUST carry that decoder configuration: the
// episode-level lane decision (ticket 16) locks the canonical x264 avcC before
// the render, and an allowlisted NVENC output must then be rewritten instead of
// accepted untouched.
func canonicalizeOutputMP4Result(ctx context.Context, path, profileID, requiredExtradata string, acceptedCodecConfig ...string) (canonicalPassResult, error) {
	profile, err := media.ResolveProfile(profileID)
	if err != nil {
		return canonicalPassResult{}, err
	}
	requiredExtradata = normalizeCodecConfig(requiredExtradata)
	if len(acceptedCodecConfig) > 0 {
		profile.AcceptedCodecConfigSHA256 = append(append([]string(nil), profile.AcceptedCodecConfigSHA256...), acceptedCodecConfig...)
	}
	if requiredExtradata != "" {
		if requiredExtradata == normalizeCodecConfig(profile.CodecConfigSHA256) {
			// The episode requires the canonical x264 identity: a recertified
			// native avcC is a valid SOURCE but not this episode's deliverable.
			// Drop the allowlist for this artifact so the pass emits x264.
			profile.AcceptedCodecConfigSHA256 = nil
		} else if !profile.AcceptsCodecConfig(requiredExtradata) {
			return canonicalPassResult{}, fmt.Errorf("%w: required avcC %s is not a certified identity for profile %s", ErrCanonicalProfileRejected, requiredExtradata, profileID)
		}
	}
	logCanonicalSourceProbe(ctx, path)
	// The single-session canonical lane publishes the avcC it emitted in the
	// renderer receipt (TICKET-CANONICAL-X264-SINGLE-SESSION). When that
	// receipt certifies the required parameter sets for THIS file, the artifact
	// is already the deliverable: the pass has nothing to decide, so it neither
	// re-encodes nor pays the confirmation ffprobe that used to be the last
	// duplicated read in the finalize.
	receiptTarget := normalizeCodecConfig(profile.CodecConfigSHA256)
	if requiredExtradata != "" {
		receiptTarget = requiredExtradata
	}
	if receiptCertifiesCanonicalIdentity(path, receiptTarget) {
		return canonicalPassResult{Outcome: canonicalOutcomePassthroughReceipt}, nil
	}
	// A renderer receipt describes bytes the renderer just wrote. With no
	// NVENC allowlist configured those bytes cannot already carry the canonical
	// x264 identity (refs=1/bf=0/SPS-PPS of the x264 lane), so the pass must
	// run and the source probe would only re-read a file Chronon just emitted:
	// two ffprobe processes that can never change the decision. The probe is
	// kept exactly where it can change it — an allowlist may accept a
	// recertified native avcC as-is, and an artifact with no render receipt (a
	// retry of a previously canonicalized file) may already be canonical.
	if needsCanonicalEncodeFromRenderReceipt(path, receiptTarget, len(profile.AcceptedCodecConfigSHA256) > 0) {
		return encodeOutcome(ctx, path, profile, profileID, "")
	}
	existing, err := media.ProbeFile(ctx, path)
	if err != nil {
		return canonicalPassResult{}, fmt.Errorf("probe source: %w", err)
	}
	if err := profile.ValidateProbe(existing); err == nil {
		if requiredExtradata == "" || normalizeCodecConfig(existing.CodecConfigSHA256) == requiredExtradata {
			return canonicalPassResult{Outcome: canonicalOutcomePassthroughProbe}, nil
		}
	}
	fallback := ""
	// The native lane can already carry the accepted avcC and every stream
	// fact; what a chunk does not guarantee is the container contract (track
	// timebase and zero start PTS). Try the packet-copy remux before paying
	// for a full x264 re-encode. It validates the temp file against the same
	// profile and returns false when the bytes need a real encode.
	if isCanonicalOverlayV3(profileID) && profile.AcceptsCodecConfig(existing.CodecConfigSHA256) &&
		(requiredExtradata == "" || normalizeCodecConfig(existing.CodecConfigSHA256) == requiredExtradata) {
		remuxed, err := remuxCanonicalV3(ctx, path, profile)
		if err != nil {
			return canonicalPassResult{}, err
		}
		if remuxed {
			return canonicalPassResult{Outcome: canonicalOutcomeRemuxCopy}, nil
		}
		fallback = canonicalFallbackRemuxDeclined
	}
	return encodeOutcome(ctx, path, profile, profileID, fallback)
}

func encodeOutcome(ctx context.Context, path string, profile media.OutputProfile, profileID, fallback string) (canonicalPassResult, error) {
	if _, err := encodeCanonicalOutput(ctx, path, profile, profileID); err != nil {
		return canonicalPassResult{}, err
	}
	return canonicalPassResult{Outcome: canonicalOutcomeEncodeX264, FallbackCause: fallback}, nil
}

func normalizeCodecConfig(hash string) string {
	return strings.ToLower(strings.TrimSpace(hash))
}

// logCanonicalSourceProbe logs the raw artifact identity only when an operator
// opts in with RENDERINGGEN_LOG_CANONICAL_SOURCE=1.
func logCanonicalSourceProbe(ctx context.Context, path string) {
	if os.Getenv("RENDERINGGEN_LOG_CANONICAL_SOURCE") != "1" {
		return
	}
	source, err := media.ProbeFile(ctx, path)
	if err != nil {
		log.Printf("canonical source probe failed: %v", err)
		return
	}
	log.Printf("canonical source probe: avcc=%s timescale=%d/%d fps=%d/%d profile=%s level=%s gop=%d closed=%t",
		source.CodecConfigSHA256,
		source.VideoTimeBaseNum, source.VideoTimeBaseDen,
		source.FPSNum, source.FPSDen, source.CodecProfile, source.VideoLevel,
		source.KeyframeInterval, source.ClosedGOP)
}

// remuxCanonicalV3 rewrites a native V3 artifact's container timing without
// touching its video packets. NVENC already emits the accepted avcC, closed
// GOP 48, an IDR first frame and PTS 0 for this lane; the one missing fact on
// a chunk is the MP4 track timebase (1/12288 from the muxer instead of the
// certified 1/90000). `-video_track_timescale` rewrites the track, so every
// decoded frame stays byte-identical while the pass costs milliseconds
// instead of the ~13.6 s x264 encode measured per 720-frame child. Do NOT
// rebase timestamps here: `setts=ts=TS-STARTPTS` collapses DTS onto PTS and
// makes a B-frame chunk fail closed-GOP certification. The temp file is
// validated against the FULL V3 profile before it replaces the artifact; any
// failure (unsupported remux, non-zero PTS, wrong GOP cadence, unexpected
// avcC) returns false and the caller falls back to the x264 recipe.
func remuxCanonicalV3(ctx context.Context, path string, profile media.OutputProfile) (bool, error) {
	temp := path + ".canonical-remux.tmp.mp4"
	defer os.Remove(temp) // best-effort: the temp path is ours and the primary error is returned
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", path,
		"-map", "0:v:0", "-an", "-c", "copy",
		"-video_track_timescale", strconv.Itoa(profile.VideoTimeBaseDen),
		"-movflags", "+faststart",
		temp,
	}
	if _, err := exec.CommandContext(ctx, media.FFmpegBinary(), args...).CombinedOutput(); err != nil {
		// A remux failure is not fatal: the x264 path is the certified
		// fallback and still emits the profile.
		return false, nil
	}
	probeStart := time.Now()
	probe, err := media.ProbeFile(ctx, temp)
	if err != nil {
		return false, fmt.Errorf("probe canonical remux: %w", err)
	}
	probeMS := float64(time.Since(probeStart).Microseconds()) / 1000
	if err := profile.ValidateProbe(probe); err != nil {
		return false, nil
	}
	hashStart := time.Now()
	digest, size, err := hashio.File(temp)
	if err != nil {
		return false, fmt.Errorf("hash canonical remux: %w", err)
	}
	hashMS := float64(time.Since(hashStart).Microseconds()) / 1000
	if err := writeCanonicalOverlayReceipt(path, probe, digest, size, probeMS, hashMS); err != nil {
		return false, err
	}
	if err := os.Rename(temp, path); err != nil {
		return false, fmt.Errorf("publish canonical remux: %w", err)
	}
	return true, nil
}

// encodeCanonicalOutput rewrites one artifact with the exact canonical x264
// recipe, certifies the emitted bytes and installs them atomically.
func encodeCanonicalOutput(ctx context.Context, path string, profile media.OutputProfile, profileID string) (bool, error) {
	keepAudio := !isCanonicalOverlayV3(profileID)
	temp := path + ".canonical.tmp.mp4"
	defer os.Remove(temp) // best-effort temp cleanup; ffmpeg overwrites it with -y
	// media.FFmpegBinary(), not the literal "ffmpeg": the profile constants
	// certify the bytes THIS binary emits, so a deployment that pins a build
	// through media.ffmpeg_binary must have the certified pass use it. A
	// PATH lookup here would let the gate certify one build and the pin name
	// another.
	cmd := exec.CommandContext(ctx, media.FFmpegBinary(), canonicalOutputFFmpegArgs(path, temp, keepAudio, profile.FPSNum, profile.FPSDen)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Errorf("canonical encode via %s: %w: %s", media.FFmpegBinary(), err, output)
	}

	probeStart := time.Now()
	probe, err := media.ProbeFile(ctx, temp)
	if err != nil {
		return false, fmt.Errorf("probe canonical output: %w", err)
	}
	probeMS := float64(time.Since(probeStart).Microseconds()) / 1000
	if err := profile.ValidateProbe(probe); err != nil {
		// Name the encoder that produced the rejected bytes. The avcC check is
		// the one dimension whose failure is otherwise unattributable: a
		// drifted constant, a changed recipe and a different ffmpeg build all
		// read as `SPS/PPS fingerprint`. The identity costs one `-version` on
		// a fatal path and turns the next occurrence into a diagnosis.
		return false, fmt.Errorf("%w: %s (encoder %s): %w", ErrCanonicalProfileRejected, profile.ID, media.ToolchainIdentity(ctx), err)
	}

	hashStart := time.Now()
	digest, size, err := hashio.File(temp)
	if err != nil {
		return false, fmt.Errorf("hash canonical output: %w", err)
	}
	hashMS := float64(time.Since(hashStart).Microseconds()) / 1000
	if err := writeCanonicalOverlayReceipt(path, probe, digest, size, probeMS, hashMS); err != nil {
		return false, err
	}
	if err := os.Rename(temp, path); err != nil {
		return false, fmt.Errorf("publish canonical output: %w", err)
	}
	return true, nil
}
