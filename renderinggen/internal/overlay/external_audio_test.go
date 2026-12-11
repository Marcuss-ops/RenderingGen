package overlay

import (
	"strings"
	"testing"
)

// TestCompileResolvesExternalAudioMaster pins the SFX audio-only lane: the
// overlay plan names a pre-mixed master by content hash, the compiler registers
// it like every other input, and the processor can resolve its workspace path
// without touching the source video layer.
func TestCompileResolvesExternalAudioMaster(t *testing.T) {
	const audioSHA = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	const audioPath = "assets/semantic/audio-ext/audio.m4a"

	raw := strings.Replace(string(clipSemanticFixture()), `"audio": {`,
		`"audio": {"asset_refs": [{"asset_id": "audio-ext", "sha256": "`+audioSHA+`", "url": "`+audioPath+`", "media_type": "audio/mp4"}],`, 1)

	result, err := CompileSemantic([]byte(raw))
	if err != nil {
		t.Fatalf("CompileSemantic: %v", err)
	}
	if result.Plan == nil || result.Plan.Output.Audio == nil {
		t.Fatal("compiled plan lost the audio block")
	}
	if got := result.Plan.Output.Audio.ExternalAudioPath; got != audioPath {
		t.Fatalf("external audio path = %q, want %q", got, audioPath)
	}
	if got := result.Plan.Output.Audio.ExternalAudioSHA256; got != audioSHA {
		t.Fatalf("external audio sha = %q, want %q", got, audioSHA)
	}
	for _, asset := range result.Assets {
		if asset.Hash == audioSHA && asset.LogicalPath == audioPath {
			return
		}
	}
	t.Fatalf("external audio asset missing from the compile manifest: %+v", result.Assets)
}
