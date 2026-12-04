// gop_probe.go owns the closed-GOP certification probe: it reads the video
// stream's sync-sample (keyframe) packet table with constant memory and
// decides whether every GOP boundary occurs at a strictly regular interval.
package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
)

// probeClosedGOP inspects the video stream's sync-sample (keyframe) table and
// certifies a uniform closed-GOP structure. It fails closed: any probe or
// container error yields false, never a guess. The same scan reports the
// measured GOP length in frames (packet-index spacing between uniform
// keyframes); 0 means the cadence was never proven, never a guessed interval.
//
// It returns the verdict plus an "uncertifiable" flag that separates the two
// reasons a verdict can be false: the cadence was actually read and is not
// uniform ("invalid"), or the probe never produced a packet table at all
// (ffprobe missing, unreadable file, unsupported flags). Without that flag a
// deployment without ffprobe reports closed_gop=false forever and is
// indistinguishable from a renderer emitting open GOPs — silently disabling
// the copy-only fast path.
//
// The ffprobe packet table is stream-decoded with json.Decoder instead of
// cmd.Output(): -show_packets emits one JSON record per packet for the WHOLE
// clip, and buffering that document in RAM scaled with clip length (MBs of
// JSON for long-form content on every finalize). The decoder keeps memory
// constant while ffprobe streams, and a broken cadence aborts the probe (and
// the ffprobe process) as soon as it is provable.
var errGOPCadenceInvalid = errors.New("gop cadence invalid")

func probeClosedGOP(ctx context.Context, path string) (closedGOP bool, uncertifiable bool, keyframeInterval int) {
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, FFprobeBinary(), "-v", "error", "-select_streams", "v:0",
		"-show_packets", "-show_entries", "packet=flags", "-of", "json", path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		log.Printf("media: ffprobe %s: closed-GOP probe pipe: %v (closed_gop=false, uncertifiable)", path, err)
		return false, true, 0
	}
	if err := cmd.Start(); err != nil {
		log.Printf("media: ffprobe %s: closed-GOP probe start: %v (closed_gop=false, uncertifiable)", path, err)
		return false, true, 0
	}
	// StdoutPipe's contract forbids Wait before every read completes: drain
	// first, then Wait (or cancel + Wait on an early exit).
	positions, packetCount, err := readGOPPacketTable(stdout)
	if errors.Is(err, errGOPCadenceInvalid) {
		cancel()
		// Wait reaps the canceled child; the cadence failure is the result.
		_ = cmd.Wait()
		return false, false, 0
	}
	if err != nil {
		return failProbe(cancel, cmd, path, err)
	}
	if err := cmd.Wait(); err != nil {
		log.Printf("media: ffprobe %s: closed-GOP probe failed: %v (closed_gop=false, uncertifiable)", path, err)
		return false, true, 0
	}
	if !closedGOPPositionsCadence(positions, packetCount) {
		return false, false, 0
	}
	interval := 0
	if len(positions) >= 2 {
		interval = positions[1] - positions[0]
	}
	return true, false, interval
}

// canonicalKeyframeInterval is the assembly-ready GOP length in frames. The
// short-window tolerance below is sound only for this canonical cadence: the
// canonical encoder recipe pins b_frames=0 and closed GOPs, so a uniform
// keyframe prefix in a clip that ends before the next boundary cannot hide a
// cross-GOP reference.
const canonicalKeyframeInterval = 48

// readGOPPacketTable stream-decodes ffprobe's packet array without ever
// buffering the whole clip. It returns errGOPCadenceInvalid as soon as three
// keyframes prove the cadence broken, so the caller can reap ffprobe early.
// packetCount is the number of packets actually decoded (the clip's frame
// count from the same scan), which the short-window cadence rule needs.
func readGOPPacketTable(r io.Reader) (positions []int, packetCount int, err error) {
	dec := json.NewDecoder(r)
	if err := expectJSONDelim(dec, '{'); err != nil {
		return nil, 0, err
	}
	key, err := dec.Token()
	if err != nil {
		return nil, 0, err
	}
	if k, ok := key.(string); !ok || k != "packets" {
		return nil, 0, fmt.Errorf("unexpected top-level key %v", key)
	}
	if err := expectJSONDelim(dec, '['); err != nil {
		return nil, 0, err
	}
	positions = make([]int, 0, 16)
	step := 0
	packetIndex := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				err = fmt.Errorf("unterminated packets array")
			}
			return nil, 0, err
		}
		d, isDelim := tok.(json.Delim)
		if isDelim && d == ']' {
			break
		}
		if !isDelim || d != '{' {
			return nil, 0, fmt.Errorf("unexpected packet-table token %v", tok)
		}
		keyTok, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		valueTok, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		closeTok, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		if k, ok := keyTok.(string); !ok || k != "flags" {
			return nil, 0, fmt.Errorf("unexpected packet key %v", keyTok)
		}
		flags, ok := valueTok.(string)
		if !ok {
			return nil, 0, fmt.Errorf("packet flags value is not a string: %v", valueTok)
		}
		if cd, ok := closeTok.(json.Delim); !ok || cd != '}' {
			return nil, 0, fmt.Errorf("unexpected packet close %v", closeTok)
		}
		if strings.Contains(flags, "K") {
			positions = append(positions, packetIndex)
			if len(positions) >= 3 {
				if positions[len(positions)-1]-positions[len(positions)-2] != step {
					return nil, 0, errGOPCadenceInvalid
				}
			} else if len(positions) == 2 {
				step = positions[1] - positions[0]
				if step <= 0 {
					return nil, 0, errGOPCadenceInvalid
				}
			}
		}
		packetIndex++
	}
	return positions, packetIndex, nil
}

// expectJSONDelim asserts the next decoder token is the given delimiter.
func expectJSONDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); ok && d == want {
		return nil
	}
	return fmt.Errorf("expected %q, got %v", want, tok)
}

// failProbe cancels the ffprobe child, drains its exit status and logs the
// failed closed-GOP probe so the degradation is never silent. It always
// reports false + uncertifiable: no packet table was decoded, so the cadence
// was never observed (distinct from a decoded but non-uniform cadence).
func failProbe(cancel context.CancelFunc, cmd *exec.Cmd, path string, cause error) (bool, bool, int) {
	cancel()
	// Wait is required to reap the canceled child; its error is not the probe
	// result (the decode cause below is).
	_ = cmd.Wait()
	log.Printf("media: ffprobe %s: closed-GOP probe decode failed: %v (closed_gop=false, uncertifiable)", path, cause)
	return false, true, 0
}

// closedGOPPositionsCadence is the single cadence decision over keyframe
// packet indices (0-based): keyframes must occur at strictly uniform packet
// intervals starting at the first packet (positions 0, L, 2L, ...). Uniform IDR
// boundaries are the observable signature of closed-GOP encoding (each GOP
// starts an independent IDR at a fixed cadence), while scene-cut or open GOP
// structures break the cadence.
//
// Two full intervals are required to PROVE a cadence over open-ended content.
// A clip that ends before the next expected boundary, however, exposes only a
// cadence prefix — and that is the complete GOP structure of the artifact. The
// fused-batch windows that burned the r79 lane (13–192 frames) carry at most
// two keyframes, so requiring three made every clip under 4s fail
// VELOX_ASSEMBLY_READY_V1 even though the encoder produced valid closed GOPs:
//   - one keyframe at 0 in a clip no longer than one canonical GOP is a single
//     closed GOP (there is no boundary to cross);
//   - keyframes {0, 48} in a clip that ends before frame 96 are the complete,
//     uniform cadence of that clip.
//
// A longer clip missing its next 48-frame keyframe is a real cadence break and
// still fails closed.
//
// The streaming probe collects positions directly and never materializes a
// per-packet flag array, so there is exactly one implementation of this rule.
func closedGOPPositionsCadence(positions []int, packetCount int) bool {
	if len(positions) == 0 || positions[0] != 0 {
		return false
	}
	if len(positions) == 1 {
		return packetCount > 0 && packetCount <= canonicalKeyframeInterval
	}
	expected := positions[1] - positions[0]
	if expected <= 0 {
		return false
	}
	for i := 2; i < len(positions); i++ {
		if positions[i]-positions[i-1] != expected {
			return false
		}
	}
	if len(positions) == 2 {
		// The single observed interval must be the canonical cadence and the
		// clip must end before the next expected boundary; a drifted interval
		// (e.g. 30) is caught here and by the profile's 48-frame pin.
		return expected == canonicalKeyframeInterval && positions[1]+expected >= packetCount
	}
	return true
}
