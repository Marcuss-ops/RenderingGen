package motion

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPresentationCatalogHelpersRejectInvalidMetadata(t *testing.T) {
	if err := validateEntityPresentationCatalog(nil, nil); err == nil || !strings.Contains(err.Error(), "missing entity_presentation") {
		t.Fatalf("empty raw: got %v", err)
	}
	if err := validateEntityPresentationCatalog(json.RawMessage(`{"schema":"bad"}`), nil); err == nil || !strings.Contains(err.Error(), "invalid entity_presentation") {
		t.Fatalf("bad header: got %v", err)
	}
	family := PresentationFamily{ID: "metric_v1"}
	if err := validatePresentationFamilyMetadata(family); err == nil || !strings.Contains(err.Error(), "invalid metadata") {
		t.Fatalf("empty family: got %v", err)
	}
	family = PresentationFamily{ID: "metric_v1", SupportedTemplate: "t", SupportedContent: []string{"a"}, RenderSafe: true, DurationBounds: DurationBounds{MinimumFrames: 10, MaximumFrames: 20}, Presets: []PresentationPreset{{ID: "p"}}}
	if err := validatePresentationFamilyMetadata(family); err != nil {
		t.Fatalf("valid family: got %v", err)
	}
	renderSafe := true
	d := MotionDefinition{ID: "p", Category: "other", SupportedTemplate: "t", RenderSafe: &renderSafe, DurationBounds: &family.DurationBounds, SupportedContent: []string{"a"}}
	if err := validatePresentationPresetMetadata(family, family.Presets[0], d); err == nil || !strings.Contains(err.Error(), "does not match canonical") {
		t.Fatalf("mismatched preset: got %v", err)
	}
}

func TestVisualAccentsRecipeHelpersRejectInvalidShapes(t *testing.T) {
	d := MotionDefinition{ID: "m", Category: "paint_v1"}
	if err := validatePaintRecipe(d, &ImageMotionRecipe{}); err == nil || !strings.Contains(err.Error(), "field mask") {
		t.Fatalf("paint without mask: got %v", err)
	}
	d = MotionDefinition{ID: "m", Category: "brush_v1"}
	if err := validateBrushRecipe(d, &ImageMotionRecipe{}); err == nil || !strings.Contains(err.Error(), "stroked path components") {
		t.Fatalf("brush without components: got %v", err)
	}
	d = MotionDefinition{ID: "m", Category: "web_rect_v1"}
	if err := validateWebRectRecipe(d, &ImageMotionRecipe{Components: []ImageMotionComponent{{ID: "c", Type: "shape", Shape: "ellipse"}}}); err == nil || !strings.Contains(err.Error(), "rounded panel") {
		t.Fatalf("web_rect wrong shape: got %v", err)
	}
	d = MotionDefinition{ID: "m", Category: "light_leak_v1"}
	if err := validateLightLeakRecipe(d, &ImageMotionRecipe{Components: []ImageMotionComponent{{ID: "c", Type: "shape", Shape: "ellipse"}}}); err != nil {
		t.Fatalf("light_leak valid: got %v", err)
	}
	shape := MotionDefinition{ID: "m", Category: "brush_v1", Unit: "layer", Enter: 1, Exit: 0, Targets: []string{"x"}}
	if err := validateVisualAccentsShape(shape); err != nil {
		t.Fatalf("valid visual accent shape: got %v", err)
	}
	shape.Requires3D = boolPtr(true)
	if err := validateVisualAccentsShape(shape); err == nil || !strings.Contains(err.Error(), "requires_3d") {
		t.Fatalf("camera truthfulness: got %v", err)
	}
}

func TestValidateImageMotionTrackBranches(t *testing.T) {
	base := TrackDefinition{Property: "opacity", Keyframes: []AnimationKeyframe{{Frame: 0, Value: 0.0}, {Frame: 10, Value: 1.0}}}
	if err := validateImageMotionTrack("m", "owner", base); err != nil {
		t.Fatalf("valid track: got %v", err)
	}
	badProp := base
	badProp.Property = "bogus"
	if err := validateImageMotionTrack("m", "owner", badProp); err == nil || !strings.Contains(err.Error(), "unsupported image-renderer property") {
		t.Fatalf("bad property: got %v", err)
	}
	badEasing := base
	badEasing.Easing = "bogus"
	if err := validateImageMotionTrack("m", "owner", badEasing); err == nil || !strings.Contains(err.Error(), "unsupported easing") {
		t.Fatalf("bad easing: got %v", err)
	}
	badTrim := TrackDefinition{Property: "trim", Keyframes: []AnimationKeyframe{{Frame: 0, Value: []any{0.5, 0.2}}, {Frame: 5, Value: []any{0.0, 1.0}}}}
	if err := validateImageMotionTrack("m", "owner", badTrim); err == nil || !strings.Contains(err.Error(), "trim values require") {
		t.Fatalf("bad trim: got %v", err)
	}
	badColor := TrackDefinition{Property: "stroke_color", Keyframes: []AnimationKeyframe{{Frame: 0, Value: []any{2.0, 0.0, 0.0, 1.0}}, {Frame: 5, Value: []any{0.0, 0.0, 0.0, 1.0}}}}
	if err := validateImageMotionTrack("m", "owner", badColor); err == nil || !strings.Contains(err.Error(), "channels must be in [0, 1]") {
		t.Fatalf("bad color: got %v", err)
	}
}

func boolPtr(v bool) *bool { return &v }
