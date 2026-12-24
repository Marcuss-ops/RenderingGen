package overlay

import (
	"math"
	"strings"
	"testing"
)

func TestNormalizeLegacyMillisTimingRejectsOverflow(t *testing.T) {
	item := semanticItem{ID: "clip", StartMS: 0, EndMS: math.MaxInt64/1000 + 1}
	err := normalizeSemanticItemTiming(&item)
	if err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("normalizeSemanticItemTiming() = %v, want overflow error", err)
	}
}

func TestNormalizeLegacyMillisTimingAcceptsSeconds(t *testing.T) {
	duration := int64(2000)
	item := semanticItem{ID: "clip", StartMS: 0, EndMS: 2000, DurationMS: &duration}
	if err := normalizeSemanticItemTiming(&item); err != nil {
		t.Fatalf("normalizeSemanticItemTiming() = %v, want nil", err)
	}
}

func TestApplyChartParamsRejectsInvalidFields(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"unknown key", map[string]any{"chart": map[string]any{"bogus": 1}}, "unsupported property"},
		{"bad chart type", map[string]any{"chart_type": "radar", "data": []any{1.0}}, "chart_type is unsupported"},
		{"non numeric data", map[string]any{"data": []any{"nope"}}, "finite numbers"},
		{"empty data", map[string]any{"chart_type": "bar"}, "non-empty data"},
		{"bad colors", map[string]any{"data": []any{1.0}, "colors": []any{42.0}}, "chart color is invalid"},
	}
	for _, tc := range cases {
		shape := LayerShape{}
		err := applyChartParams(&shape, resolvedItem{Item: semanticItem{ID: "chart"}, Params: tc.params}, "chart")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: applyChartParams() = %v, want error containing %q", tc.name, err, tc.want)
		}
	}
}

func TestApplyChartParamsAcceptsValidChart(t *testing.T) {
	shape := LayerShape{}
	params := map[string]any{"chart_type": "line", "data": []any{1.0, 2.5}}
	if err := applyChartParams(&shape, resolvedItem{Item: semanticItem{ID: "chart"}, Params: params}, "chart"); err != nil {
		t.Fatalf("applyChartParams() = %v, want nil", err)
	}
	if shape.Chart == nil || shape.Chart.ChartType != "line" || len(shape.Chart.Data) != 2 {
		t.Fatalf("unexpected chart %+v", shape.Chart)
	}
}

func TestValidateTextRuntimeOverridesBranches(t *testing.T) {
	if err := validateTextRuntimeOverrides(map[string]any{"cursor_color": "#FFFFFF"}, "i", KindPrimitive, "preset", false, false); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("cursor key: got %v, want unsupported error", err)
	}
	if err := validateTextRuntimeOverrides(map[string]any{"font_size_px": 32.0}, "i", KindShape, "preset", true, false); err == nil || !strings.Contains(err.Error(), "non-text layer") {
		t.Fatalf("shape text key: got %v, want non-text layer error", err)
	}
	if err := validateTextRuntimeOverrides(map[string]any{"font_size_px": 32.0}, "i", KindMap, "", false, false); err != nil {
		t.Fatalf("map text key: got %v, want nil", err)
	}
	if err := validateTextRuntimeOverrides(map[string]any{"font_size_px": 32.0}, "i", KindPrimitive, "", false, false); err == nil || !strings.Contains(err.Error(), "text preset") {
		t.Fatalf("preset required: got %v, want preset error", err)
	}
	if err := validateTextRuntimeOverrides(map[string]any{"font_size_px": 32.0}, "i", KindPrimitive, "preset", false, false); err != nil {
		t.Fatalf("preset present: got %v, want nil", err)
	}
}

func TestValidateMapPresentationParamsRejectsInvalidBlocks(t *testing.T) {
	item := semanticItem{ID: "map", Map: &SemanticMap{}}
	if err := validateMapPresentationParams(item); err != nil {
		t.Fatalf("empty params: got %v, want nil", err)
	}
	item.Params = map[string]any{"map_place": "two\nlines"}
	if err := validateMapPresentationParams(item); err == nil {
		t.Fatal("multiline map_place accepted")
	}
	item.Params = map[string]any{"map_camera_animation": "not-certified"}
	if err := validateMapPresentationParams(item); err == nil {
		t.Fatal("unknown camera animation accepted")
	}
	item.Params = map[string]any{"map_group": map[string]any{"index": 2.0, "count": 1.0, "size": 1.0}}
	if err := validateMapPresentationParams(item); err == nil {
		t.Fatal("invalid map_group accepted")
	}
	item.Params = map[string]any{"map_group": map[string]any{"index": 1.0, "count": 2.0, "size": 1.0}}
	if err := validateMapPresentationParams(item); err != nil {
		t.Fatalf("valid map_group: got %v, want nil", err)
	}
}

func TestValidateMapLODsBranches(t *testing.T) {
	static := semanticItem{ID: "map", Map: &SemanticMap{}}
	if err := validateMapLODs(static, 1920, 1080); err == nil || !strings.Contains(err.Error(), "basemap asset") {
		t.Fatalf("static without asset: got %v, want basemap error", err)
	}
	camera := semanticItem{ID: "map", Map: &SemanticMap{CameraMove: &SemanticMapCameraMove{}}}
	if err := validateMapLODs(camera, 1920, 1080); err == nil || !strings.Contains(err.Error(), "2..") {
		t.Fatalf("camera without LODs: got %v, want LOD count error", err)
	}
}
