package overlay

import (
	"strings"
	"testing"
)

func TestCompileClipTransitionFlashAndDipToBlack(t *testing.T) {
	for _, family := range []string{"flash", "dip_to_black"} {
		raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"p","video_id":"v","width":1280,"height":720,"fps_num":30,"fps_den":1,"items":[{"id":"cut-` + family + `","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":1000,"end_ms":1400,"params":{"transition_type":"` + family + `"}}]}`)
		result, err := CompileSemantic(raw)
		if err != nil {
			t.Fatalf("%s: %v", family, err)
		}
		if result.Plan == nil || len(result.Plan.Layers) != 1 {
			t.Fatalf("%s: layers = %+v", family, result.Plan)
		}
		layer := result.Plan.Layers[0]
		if layer.Type != "shape" || layer.Shape == nil || layer.Shape.Type != "rect" {
			t.Fatalf("%s: unexpected layer = %+v", family, layer)
		}
		if layer.Animation == nil || len(layer.Animation.Tracks) != 1 || layer.Animation.Tracks[0].Property != "opacity" {
			t.Fatalf("%s: opacity track missing: %+v", family, layer.Animation)
		}
		if len(layer.Animation.Tracks[0].Keyframes) != 3 {
			t.Fatalf("%s: keyframes = %+v", family, layer.Animation.Tracks[0].Keyframes)
		}
	}
}

func TestCompileClipTransitionRejectsUnknownFamilyAndAssets(t *testing.T) {
	cases := []string{
		`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"p","video_id":"v","width":1280,"height":720,"fps_num":30,"fps_den":1,"items":[{"id":"x","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":0,"end_ms":400,"params":{"transition_type":"glitch"}}]}`,
		`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"p","video_id":"v","width":1280,"height":720,"fps_num":30,"fps_den":1,"items":[{"id":"x","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":0,"end_ms":400,"params":{"transition_type":"flash"}}]}`,
	}
	for i, raw := range cases {
		if i == 1 {
			// Add an asset_ref to the otherwise valid flash item: it must fail.
			raw = strings.Replace(raw, `"params":`, `"asset_refs":[{"asset_id":"a","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","url":"https://store.example/a.png","media_type":"image/png"}],"params":`, 1)
		}
		if _, err := CompileSemantic([]byte(raw)); err == nil {
			t.Fatalf("case %d: invalid clip transition accepted", i)
		}
	}
}
