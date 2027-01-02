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
		if !layer.ScreenSpace {
			t.Fatalf("%s: full-canvas plate must be screen_space", family)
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

func TestCompileClipTransitionWhipPanAndZoomThroughUseNativeBlur(t *testing.T) {
	cases := []struct {
		family    string
		wantLayer int
		effect    string
		motion    string
	}{
		{family: "whip_pan", wantLayer: 1, effect: "directional_blur", motion: "position_x"},
		{family: "zoom_through", wantLayer: 1, effect: "gaussian_blur", motion: "scale_x"},
	}
	for _, tc := range cases {
		t.Run(tc.family, func(t *testing.T) {
			raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"p","video_id":"v","width":1280,"height":720,"fps_num":30,"fps_den":1,"items":[{"id":"cut-` + tc.family + `","kind":"clip_transition","template_id":"CLIP_TRANSITION","start_ms":1000,"end_ms":1400,"params":{"transition_type":"` + tc.family + `"}}]}`)
			result, err := CompileSemantic(raw)
			if err != nil {
				t.Fatalf("%s: %v", tc.family, err)
			}
			if result.Plan == nil || len(result.Plan.Layers) != tc.wantLayer {
				t.Fatalf("%s: layers = %d, want %d", tc.family, len(result.Plan.Layers), tc.wantLayer)
			}
			for _, layer := range result.Plan.Layers {
				if layer.Type != "shape" {
					t.Fatalf("%s: layer type = %q, want shape", tc.family, layer.Type)
				}
				if len(layer.Effects) != 1 || layer.Effects[0].Type != tc.effect {
					t.Fatalf("%s: effects = %+v, want one %s", tc.family, layer.Effects, tc.effect)
				}
				if !layer.ScreenSpace {
					t.Fatalf("%s: transition plate must be screen_space", tc.family)
				}
				if tc.family == "whip_pan" {
					gradient, ok := layer.Shape.Fill.(*LayerGradient)
					if !ok || len(gradient.ColorStops) < 2 || len(gradient.ColorStops) > 3 {
						t.Fatalf("%s: gradient must have 2..3 stops for the native GPU shape lane, got %+v", tc.family, layer.Shape)
					}
				}
				if layer.Animation == nil {
					t.Fatalf("%s: missing animation", tc.family)
				}
				foundOpacity, foundMotion := false, false
				for _, track := range layer.Animation.Tracks {
					if track.Property == "opacity" {
						foundOpacity = true
					}
					if track.Property == tc.motion {
						foundMotion = true
					}
				}
				if !foundOpacity || !foundMotion {
					t.Fatalf("%s: tracks = %+v, want opacity and %s", tc.family, layer.Animation.Tracks, tc.motion)
				}
			}
		})
	}
}
