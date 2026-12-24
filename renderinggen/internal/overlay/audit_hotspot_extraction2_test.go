package overlay

import (
	"strings"
	"testing"
)

func TestShapeFrameBackdropHelpers(t *testing.T) {
	shape := LayerShape{}
	if err := applyShapeProceduralParams(&shape, resolvedItem{Item: semanticItem{ID: "s"}}, "shape", 100, 100); err != nil {
		t.Fatalf("empty proc params: got %v", err)
	}
	if err := applyShapeProceduralParams(&shape, resolvedItem{Item: semanticItem{ID: "s"}, Params: map[string]any{"points": 2.0}}, "shape", 100, 100); err == nil || !strings.Contains(err.Error(), "shape.points") {
		t.Fatalf("bad points: got %v", err)
	}
	shape = LayerShape{}
	params := map[string]any{"rotation_degrees": 45.0, "device_frame_kind": "phone"}
	if err := applyShapeProceduralParams(&shape, resolvedItem{Item: semanticItem{ID: "s"}, Params: params}, "device_frame", 100, 100); err != nil {
		t.Fatalf("valid proc params: got %v", err)
	}
	if shape.RotationDeg != 45 || shape.DeviceFrame != "phone" {
		t.Fatalf("unexpected shape %+v", shape)
	}

	layer := Layer{}
	if err := applyFrameTreatment(&layer, &semanticSourceFrame{}); err == nil || !strings.Contains(err.Error(), "frame requires") {
		t.Fatalf("empty frame: got %v", err)
	}
	frame := &semanticSourceFrame{Border: &semanticFrameBorder{WidthPX: 4, Color: "#000000", RadiusPX: 12}}
	if err := applyFrameTreatment(&layer, frame); err != nil {
		t.Fatalf("valid frame: got %v", err)
	}
	if layer.Radius != 8 {
		t.Fatalf("inner radius = %v, want 8", layer.Radius)
	}
	if err := applyFrameTreatment(&layer, &semanticSourceFrame{Border: &semanticFrameBorder{WidthPX: -1, Color: "#000000"}}); err == nil || !strings.Contains(err.Error(), "border width_px") {
		t.Fatalf("invalid border: got %v", err)
	}

	src := &semanticPlan{Width: 100, Height: 100}
	if spec, err := parseImageBackdrop(resolvedItem{Item: semanticItem{ID: "i"}}, src, &assetRegistry{}); err != nil || spec != nil {
		t.Fatalf("missing backdrop: spec=%v err=%v", spec, err)
	}
	spec, err := parseImageBackdrop(resolvedItem{Item: semanticItem{ID: "i"}, Params: map[string]any{"image_backdrop": map[string]any{"zoom": 2.0}}}, src, &assetRegistry{})
	if err != nil || spec == nil || spec.zoom != 2 || spec.blur != defaultSingleImageBackdropBlur {
		t.Fatalf("valid backdrop: spec=%+v err=%v", spec, err)
	}
	if _, err := parseImageBackdrop(resolvedItem{Item: semanticItem{ID: "i"}, Params: map[string]any{"image_backdrop": map[string]any{"bogus": 1}}}, src, &assetRegistry{}); err == nil || !strings.Contains(err.Error(), "unsupported property") {
		t.Fatalf("invalid backdrop property: got %v", err)
	}
}
