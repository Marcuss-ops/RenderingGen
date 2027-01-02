package overlay

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func clipMotionPlan(t *testing.T, durationMS int64, foreground int, gridScope string, motionJSON string) []byte {
	t.Helper()
	grid := ""
	if gridScope != "" {
		grid = `,"clip_grid":{"scope":"` + gridScope + `","spacing_px":64,"line_width_px":1,"color":"#33CCDD","opacity":0.2}`
	}
	raw := fmt.Sprintf(`{
		"schema_version":"renderinggen.overlay-plan.v1",
		"plan_id":"motion-test","video_id":"src",
		"width":1920,"height":1080,"fps_num":24,"fps_den":1,
		"duration_ms":%d,
		"source":{"asset_id":"src","sha256":"%s"},
		"foreground_scale_percent":%d,
		"source_frame":{"border":{"width_px":8,"color":"#FFFFFF","radius_px":20},"shadow":{"color":"#000000","opacity":0.5,"blur_px":18,"offset_x_px":0,"offset_y_px":10},"stroke":{"width_px":4,"color":"#FFCC00"}},
		"motion":%s,
		"items":[]%s
	}`, durationMS, clipTestSHA, foreground, motionJSON, grid)
	return []byte(raw)
}

func keyAt(t *testing.T, track AnimationTrack, frame int64) (float64, bool) {
	t.Helper()
	for _, key := range track.Keyframes {
		if key.Frame == frame {
			value, ok := key.Value.(float64)
			if !ok {
				t.Fatalf("track %s frame %d value is %T, not float64", track.Property, frame, key.Value)
			}
			return value, true
		}
	}
	return 0, false
}

func videoMotionBase(layer *Layer) (float64, float64) {
	if len(layer.Position) >= 2 {
		return -layer.Position[0], -layer.Position[1]
	}
	return 0, 0
}

func trackByProperty(t *testing.T, animation *LayerAnimation, property string) AnimationTrack {
	t.Helper()
	if animation == nil {
		t.Fatalf("layer has no animation; want %s track", property)
	}
	for _, track := range animation.Tracks {
		if track.Property == property {
			return track
		}
	}
	props := make([]string, 0, len(animation.Tracks))
	for _, track := range animation.Tracks {
		props = append(props, track.Property)
	}
	t.Fatalf("animation has no %s track (tracks: %v)", property, props)
	return AnimationTrack{}
}

func TestClipMotionCompilesDirectionalTracksOnSourceStrokeAndForegroundGrid(t *testing.T) {
	raw := clipMotionPlan(t, 5000, 80, "foreground", `{
		"entrance":{"type":"slide","direction":"left","duration_ms":400,"easing":"out_cubic"},
		"exit":{"type":"slide","direction":"right","duration_ms":350,"easing":"in_cubic"}
	}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic: %v", err)
	}
	if result.Plan.Canvas.DurationFrames != 120 {
		t.Fatalf("canvas duration = %d frames, want 120 (duration unchanged)", result.Plan.Canvas.DurationFrames)
	}
	var source, stroke, grid, frame *Layer
	for i := range result.Plan.Layers {
		switch result.Plan.Layers[i].ID {
		case "source":
			source = &result.Plan.Layers[i]
		case "source__stroke":
			stroke = &result.Plan.Layers[i]
		case "clip__grid":
			grid = &result.Plan.Layers[i]
		case "source__frame":
			frame = &result.Plan.Layers[i]
		}
	}
	if source == nil || stroke == nil || grid == nil || frame == nil {
		t.Fatalf("missing layers: source=%v stroke=%v grid=%v frame=%v", source != nil, stroke != nil, grid != nil, frame != nil)
	}
	if source.DurationFrames != 120 || stroke.DurationFrames != 120 || grid.DurationFrames != 120 || frame.DurationFrames != 120 {
		t.Fatalf("durations changed: source=%d stroke=%d grid=%d frame=%d, want 120", source.DurationFrames, stroke.DurationFrames, grid.DurationFrames, frame.DurationFrames)
	}
	if source.Style != nil {
		t.Fatalf("animated source must lower frame/shadow to source__frame, style still %+v", source.Style)
	}
	if frame.Style == nil || frame.Style.Shadow == nil {
		t.Fatalf("source__frame must own the card shadow, style=%+v", frame.Style)
	}
	baseX, baseY := videoMotionBase(source)
	if baseX <= 0 || baseY <= 0 {
		t.Fatalf("expected foreground-scaled video base offset, got %v/%v", baseX, baseY)
	}
	for name, layer := range map[string]*Layer{"source": source, "stroke": stroke, "grid": grid, "frame": frame} {
		track := trackByProperty(t, layer.Animation, "position_x")
		if track.Easing != "linear" {
			t.Errorf("%s track easing = %q, want linear (easing baked per frame)", name, track.Easing)
		}
	}
	track := trackByProperty(t, source.Animation, "position_x")
	yTrack := trackByProperty(t, source.Animation, "position_y")
	start, ok := keyAt(t, track, 0)
	if !ok || !(start-baseX < -100) {
		t.Fatalf("entrance left frame 0 x = %v (base %v, present=%v), want a large negative offset", start, baseX, ok)
	}
	travel := -(start - baseX)
	// out_cubic at the midpoint (5/10): 1-(1-0.5)^3 = 0.875 => 12.5% offset left.
	mid, ok := keyAt(t, track, 5)
	if !ok {
		t.Fatalf("no entrance keyframe at frame 5")
	}
	if math.Abs(mid-baseX) > 0.2*travel {
		t.Errorf("out_cubic baked midpoint offset = %v (travel %v), want closer to 0 than linear", mid-baseX, travel)
	}
	settled, ok := keyAt(t, track, 10)
	if !ok || settled != baseX {
		t.Errorf("settled frame 10 x = %v (present=%v), want base %v", settled, ok, baseX)
	}
	// Total 120 frames, exit 9 frames (ceil(350ms*24fps)): exit starts at frame 110.
	exitStart, ok := keyAt(t, track, 110)
	if !ok || exitStart != baseX {
		t.Errorf("exit start frame 110 x = %v (present=%v), want base %v", exitStart, ok, baseX)
	}
	exitMid, ok := keyAt(t, track, 114)
	if !ok || exitMid-baseX <= 0 || exitMid-baseX >= travel {
		t.Errorf("exit in_cubic midpoint frame 114 offset = %v (present=%v), want 0 < x < %v", exitMid-baseX, ok, travel)
	}
	end, ok := keyAt(t, track, 119)
	if !ok || end-baseX < 100 {
		t.Errorf("exit right last frame 119 x = %v (base %v), want a large positive offset", end, baseX)
	}
	for _, key := range yTrack.Keyframes {
		if value, _ := key.Value.(float64); value != baseY {
			t.Fatalf("horizontal slide produced y offset at frame %d: %v (want base %v)", key.Frame, value, baseY)
		}
	}
	if _, hasOpacity := func() (AnimationTrack, bool) {
		for _, tr := range source.Animation.Tracks {
			if tr.Property == "opacity" {
				return tr, true
			}
		}
		return AnimationTrack{}, false
	}(); hasOpacity {
		t.Fatalf("plain slide must not emit an opacity track")
	}
	// Stroke, foreground grid and frame carry the raw offsets; the video layer
	// carries the same offsets shifted by its base position for Chronon.
	strokeTrack := trackByProperty(t, stroke.Animation, "position_x")
	for name, layer := range map[string]*Layer{"stroke": stroke, "grid": grid, "frame": frame} {
		other := trackByProperty(t, layer.Animation, "position_x")
		if len(other.Keyframes) != len(strokeTrack.Keyframes) {
			t.Fatalf("%s keyframe count = %d, want %d", name, len(other.Keyframes), len(strokeTrack.Keyframes))
		}
		for i := range strokeTrack.Keyframes {
			a, _ := strokeTrack.Keyframes[i].Value.(float64)
			b, _ := other.Keyframes[i].Value.(float64)
			if strokeTrack.Keyframes[i].Frame != other.Keyframes[i].Frame || math.Abs(a-b) > 1e-6 {
				t.Fatalf("%s track differs from stroke at index %d: %v/%v vs %v/%v", name, i, other.Keyframes[i].Frame, b, strokeTrack.Keyframes[i].Frame, a)
			}
		}
	}
	for i := range track.Keyframes {
		a, _ := track.Keyframes[i].Value.(float64)
		b, _ := strokeTrack.Keyframes[i].Value.(float64)
		if track.Keyframes[i].Frame != strokeTrack.Keyframes[i].Frame || math.Abs((a-baseX)-b) > 1e-6 {
			t.Fatalf("source track differs from stroke offset at index %d: %v/%v vs %v/%v (base %v)", i, track.Keyframes[i].Frame, a-baseX, strokeTrack.Keyframes[i].Frame, b, baseX)
		}
	}
	doc := marshalPlan(t, raw)
	for _, want := range []string{`"position_x"`, `"easing":"linear"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("compiled chronon plan does not carry %s", want)
		}
	}
}

func TestClipMotionFourDirectionsAndSlideFade(t *testing.T) {
	cases := []struct {
		direction string
		axis      string
		sign      float64
	}{
		{"left", "position_x", -1},
		{"right", "position_x", 1},
		{"top", "position_y", -1},
		{"bottom", "position_y", 1},
	}
	for _, tc := range cases {
		t.Run(tc.direction, func(t *testing.T) {
			motion := fmt.Sprintf(`{
				"entrance":{"type":"slide_fade","direction":%q,"duration_ms":400,"easing":"out_quad"},
				"exit":{"type":"slide_fade","direction":%q,"duration_ms":350,"easing":"in_out_quad"}
			}`, tc.direction, tc.direction)
			raw := clipMotionPlan(t, 5000, 100, "", motion)
			result, err := CompileSemantic(raw)
			if err != nil {
				t.Fatalf("CompileSemantic: %v", err)
			}
			var source *Layer
			for i := range result.Plan.Layers {
				if result.Plan.Layers[i].ID == "source" {
					source = &result.Plan.Layers[i]
				}
			}
			if source == nil || source.Animation == nil {
				t.Fatalf("source animation missing")
			}
			track := trackByProperty(t, source.Animation, tc.axis)
			baseX, baseY := videoMotionBase(source)
			base := baseX
			if tc.axis == "position_y" {
				base = baseY
			}
			start, ok := keyAt(t, track, 0)
			if !ok || (start-base)*tc.sign <= 0 {
				t.Fatalf("%s entrance frame 0 = %v (base %v), want relative sign %v", tc.direction, start, base, tc.sign)
			}
			end, ok := keyAt(t, track, 119)
			if !ok || (end-base)*tc.sign <= 0 {
				t.Fatalf("%s exit frame 119 = %v (base %v), want relative sign %v", tc.direction, end, base, tc.sign)
			}
			settled, ok := keyAt(t, track, 10)
			if !ok || settled != base {
				t.Fatalf("%s settled frame 10 = %v, want base %v", tc.direction, settled, base)
			}
			opacity := trackByProperty(t, source.Animation, "opacity")
			startOpacity, _ := keyAt(t, opacity, 0)
			if startOpacity != 0 {
				t.Errorf("slide_fade entrance opacity at frame 0 = %v, want 0", startOpacity)
			}
			holdOpacity, ok := keyAt(t, opacity, 10)
			if !ok || holdOpacity != 1 {
				t.Errorf("slide_fade settled opacity = %v (present=%v), want 1", holdOpacity, ok)
			}
			endOpacity, ok := keyAt(t, opacity, 119)
			if !ok || endOpacity != 0 {
				t.Errorf("slide_fade exit opacity at last frame = %v (present=%v), want 0", endOpacity, ok)
			}
		})
	}
}

func TestClipMotionShortClipClampsAndKeepsHold(t *testing.T) {
	// 250ms at 24fps = 6 frames: entrance+exit must shrink and leave a hold.
	raw := clipMotionPlan(t, 250, 100, "", `{
		"entrance":{"type":"slide","direction":"left","duration_ms":400,"easing":"out_cubic"},
		"exit":{"type":"slide","direction":"right","duration_ms":350,"easing":"in_cubic"}
	}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic: %v", err)
	}
	if result.Plan.Canvas.DurationFrames != 6 {
		t.Fatalf("canvas duration = %d, want 6 (short clip timeline unchanged)", result.Plan.Canvas.DurationFrames)
	}
	var source *Layer
	for i := range result.Plan.Layers {
		if result.Plan.Layers[i].ID == "source" {
			source = &result.Plan.Layers[i]
		}
	}
	track := trackByProperty(t, source.Animation, "position_x")
	baseX, _ := videoMotionBase(source)
	start, _ := keyAt(t, track, 0)
	end, _ := keyAt(t, track, 5)
	if start-baseX >= 0 || end-baseX <= 0 {
		t.Fatalf("short-clip endpoints x offset start=%v end=%v, want negative start and positive end", start-baseX, end-baseX)
	}
	holdSeen := false
	for _, key := range track.Keyframes {
		if value, _ := key.Value.(float64); value == baseX {
			holdSeen = true
		}
	}
	if !holdSeen {
		t.Fatalf("short-clip motion has no hold keyframe at base %v: %+v", baseX, track.Keyframes)
	}
	// Every keyframe must stay inside the clip window; no hold frame was lost.
	last := track.Keyframes[len(track.Keyframes)-1].Frame
	if last != 5 {
		t.Fatalf("last keyframe = %d, want 5", last)
	}
}

func TestClipMotionFullCanvasGridStaysStill(t *testing.T) {
	raw := clipMotionPlan(t, 3000, 80, "full_canvas", `{
		"entrance":{"type":"slide","direction":"bottom","duration_ms":400,"easing":"out_cubic"}
	}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic: %v", err)
	}
	for i := range result.Plan.Layers {
		switch result.Plan.Layers[i].ID {
		case "source":
			if result.Plan.Layers[i].Animation == nil {
				t.Fatalf("source missing motion animation")
			}
		case "clip__grid":
			if result.Plan.Layers[i].Animation != nil {
				t.Fatalf("full_canvas grid must stay still, got animation")
			}
		}
	}
}

func TestClipMotionRejectsInvalidOrUnsupported(t *testing.T) {
	cases := []struct {
		name   string
		motion string
		want   string
	}{
		{"unknown direction", `{"entrance":{"type":"slide","direction":"diagonal","duration_ms":400}}`, "direction"},
		{"unknown type", `{"entrance":{"type":"spin","direction":"left","duration_ms":400}}`, "type"},
		{"unknown easing", `{"entrance":{"type":"slide","direction":"left","duration_ms":400,"easing":"bounce"}}`, "easing"},
		{"duration too long", `{"entrance":{"type":"slide","direction":"left","duration_ms":2001}}`, "duration_ms"},
		{"empty motion", `{}`, "entrance or exit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := clipMotionPlan(t, 3000, 100, "", tc.motion)
			_, err := CompileSemantic(raw)
			if err == nil {
				t.Fatalf("CompileSemantic accepted invalid motion %s", tc.motion)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want mention of %q", err, tc.want)
			}
		})
	}
	t.Run("motion without source", func(t *testing.T) {
		raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"no-source","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"duration_ms":1000,"background":{"kind":"color","color":[0,0,0,1]},"motion":{"entrance":{"type":"slide","direction":"left","duration_ms":400}},"items":[]}`)
		if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), "requires a source") {
			t.Fatalf("CompileSemantic error = %v, want motion requires a source", err)
		}
	})
}

// Ensure the compiler's wire plan stays valid JSON after motion tracks are added.
func TestClipMotionCompiledPlanIsValidJSON(t *testing.T) {
	raw := clipMotionPlan(t, 3000, 80, "foreground", `{"entrance":{"type":"slide_fade","direction":"top","duration_ms":400,"easing":"in_expo"}}`)
	doc := marshalPlan(t, raw)
	var decoded map[string]any
	if err := json.Unmarshal([]byte(doc), &decoded); err != nil {
		t.Fatalf("compiled plan is not valid JSON: %v", err)
	}
}

func TestClipMotionNewTypesCompileCentredGestures(t *testing.T) {
	cases := []struct {
		name      string
		typ       string
		direction string
		tracks    []string
		noTracks  []string
		blur      bool
		wipe      bool
	}{
		{name: "zoom_in", typ: "zoom_in", tracks: []string{"scale_x", "scale_y", "opacity"}},
		{name: "pop", typ: "pop", tracks: []string{"scale_x", "scale_y"}, noTracks: []string{"opacity"}},
		{name: "rotate", typ: "rotate", tracks: []string{"rotation_z", "opacity"}},
		{name: "blur_fade", typ: "blur_fade", tracks: []string{"blur", "opacity"}, blur: true},
		{name: "wipe", typ: "wipe", direction: "right", tracks: []string{"scale_x", "scale_y", "position_x"}, noTracks: []string{"opacity"}, wipe: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			motion := fmt.Sprintf(`{"entrance":{"type":"%s","duration_ms":400,"easing":"linear"}}`, tc.typ)
			if tc.direction != "" {
				motion = fmt.Sprintf(`{"entrance":{"type":"%s","direction":"%s","duration_ms":400,"easing":"linear"}}`, tc.typ, tc.direction)
			}
			result, err := CompileSemantic(clipMotionPlan(t, 3000, 80, "foreground", motion))
			if err != nil {
				t.Fatalf("CompileSemantic: %v", err)
			}
			for _, layer := range result.Plan.Layers {
				switch layer.ID {
				case "source", "source__stroke", "source__frame", "clip__grid":
				default:
					continue
				}
				for _, property := range tc.tracks {
					trackByProperty(t, layer.Animation, property)
				}
				for _, property := range tc.noTracks {
					if layer.Animation != nil {
						for _, track := range layer.Animation.Tracks {
							if track.Property == property {
								t.Fatalf("%s layer %s has unexpected %s track", tc.typ, layer.ID, property)
							}
						}
					}
				}
				if tc.blur {
					hasBlur := false
					for _, effect := range layer.Effects {
						if effect.Type == "gaussian_blur" {
							hasBlur = true
						}
					}
					if !hasBlur {
						t.Fatalf("%s layer %s missing gaussian_blur effect", tc.typ, layer.ID)
					}
				}
				if tc.wipe {
					// Chronon's compiled lane drops layer masks for video/color
					// layers, so the wipe is an anchored scale reveal: no mask and
					// the reveal-side edge stays fixed while the axis grows to 1.
					if len(layer.Masks) != 0 {
						t.Fatalf("%s layer %s must not emit masks, got %+v", tc.typ, layer.ID, layer.Masks)
					}
					scaleTrack := trackByProperty(t, layer.Animation, "scale_x")
					startScale, ok := keyAt(t, scaleTrack, 0)
					if !ok || startScale != 0 {
						t.Fatalf("%s layer %s wipe frame 0 scale_x = %v (present=%v), want 0", tc.typ, layer.ID, startScale, ok)
					}
					holdScale, ok := keyAt(t, scaleTrack, 10)
					if !ok || holdScale <= 0 {
						t.Fatalf("%s layer %s wipe hold scale_x = %v (present=%v), want > 0", tc.typ, layer.ID, holdScale, ok)
					}
					posTrack := trackByProperty(t, layer.Animation, "position_x")
					startPos, ok := keyAt(t, posTrack, 0)
					if !ok {
						t.Fatalf("%s layer %s wipe missing frame 0 position_x", tc.typ, layer.ID)
					}
					holdPos, ok := keyAt(t, posTrack, 10)
					if !ok {
						t.Fatalf("%s layer %s wipe missing frame 10 position_x", tc.typ, layer.ID)
					}
					if !(startPos > holdPos) {
						t.Fatalf("%s layer %s wipe direction right must anchor the right edge: position_x frame0=%v hold=%v", tc.typ, layer.ID, startPos, holdPos)
					}
				}
			}
		})
	}
}

func TestClipMotionBlurFadeAddsBlurredUnderstudyWindows(t *testing.T) {
	raw := clipMotionPlan(t, 3000, 80, "foreground", `{
		"entrance":{"type":"blur_fade","duration_ms":400,"easing":"linear"},
		"exit":{"type":"blur_fade","duration_ms":350,"easing":"linear"}
	}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic: %v", err)
	}
	byID := make(map[string]*Layer, len(result.Plan.Layers))
	for i := range result.Plan.Layers {
		byID[result.Plan.Layers[i].ID] = &result.Plan.Layers[i]
	}
	source := byID["source"]
	if source == nil {
		t.Fatalf("missing source layer")
	}
	baseX, baseY := videoMotionBase(source)
	in := byID["source__blur_in"]
	out := byID["source__blur_out"]
	if in == nil || out == nil {
		t.Fatalf("missing blur understudy layers: in=%v out=%v", in != nil, out != nil)
	}
	if in.StartFrame != 0 || in.DurationFrames != 10 {
		t.Fatalf("blur_in window = start %d duration %d, want 0/10", in.StartFrame, in.DurationFrames)
	}
	if out.StartFrame != 63 || out.DurationFrames != 9 {
		t.Fatalf("blur_out window = start %d duration %d, want 63/9", out.StartFrame, out.DurationFrames)
	}
	for name, layer := range map[string]*Layer{"source__blur_in": in, "source__blur_out": out} {
		if layer.Type != "video" {
			t.Fatalf("%s type = %q, want video", name, layer.Type)
		}
		if len(layer.Masks) != 0 {
			t.Fatalf("%s must not emit masks, got %+v", name, layer.Masks)
		}
		hasBlur := false
		for _, effect := range layer.Effects {
			if effect.Type == "gaussian_blur" {
				hasBlur = true
				if radius, ok := effect.Params["radius"].(float64); !ok || radius != 24 {
					t.Fatalf("%s gaussian_blur radius = %v, want 24", name, effect.Params["radius"])
				}
			}
		}
		if !hasBlur {
			t.Fatalf("%s missing static gaussian_blur effect", name)
		}
		xTrack := trackByProperty(t, layer.Animation, "position_x")
		if x, ok := keyAt(t, xTrack, 0); !ok || x != baseX {
			t.Fatalf("%s position_x frame 0 = %v (present=%v), want base %v", name, x, ok, baseX)
		}
		yTrack := trackByProperty(t, layer.Animation, "position_y")
		if y, ok := keyAt(t, yTrack, 0); !ok || y != baseY {
			t.Fatalf("%s position_y frame 0 = %v (present=%v), want base %v", name, y, ok, baseY)
		}
		if hasBlurTrack := func() bool {
			for _, track := range layer.Animation.Tracks {
				if track.Property == "blur" {
					return true
				}
			}
			return false
		}(); hasBlurTrack {
			t.Fatalf("%s must not keep the animated blur track", name)
		}
	}
	inOpacity := trackByProperty(t, in.Animation, "opacity")
	if v, ok := keyAt(t, inOpacity, 0); !ok || v != 0 {
		t.Fatalf("blur_in opacity frame 0 = %v (present=%v), want 0", v, ok)
	}
	if v, ok := keyAt(t, inOpacity, 9); !ok || math.Abs(v-0.9) > 1e-6 {
		t.Fatalf("blur_in opacity frame 9 = %v (present=%v), want 0.9", v, ok)
	}
	outOpacity := trackByProperty(t, out.Animation, "opacity")
	if v, ok := keyAt(t, outOpacity, 0); !ok || v <= 0 {
		t.Fatalf("blur_out opacity frame 0 = %v (present=%v), want > 0", v, ok)
	}
	if v, ok := keyAt(t, outOpacity, 8); !ok || v != 0 {
		t.Fatalf("blur_out opacity frame 8 = %v (present=%v), want 0", v, ok)
	}
	if len(outOpacity.Keyframes) != 9 {
		t.Fatalf("blur_out opacity keys = %d, want 9", len(outOpacity.Keyframes))
	}
}

func TestClipMotionNewTypesRejectUnknownAndMissingWipeDirection(t *testing.T) {
	cases := []struct {
		name   string
		motion string
		want   string
	}{
		{"spin", `{"entrance":{"type":"spin","direction":"left","duration_ms":400}}`, "type"},
		{"wipe no direction", `{"entrance":{"type":"wipe","duration_ms":400}}`, "direction"},
		{"zoom bad direction", `{"entrance":{"type":"zoom_in","direction":"diagonal","duration_ms":400}}`, "direction"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileSemantic(clipMotionPlan(t, 3000, 80, "foreground", tc.motion))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want mention of %q", err, tc.want)
			}
		})
	}
}
