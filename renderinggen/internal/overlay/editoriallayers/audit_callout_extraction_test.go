package editoriallayers

import (
	"strings"
	"testing"
)

func TestCalloutGeometryValidationBranches(t *testing.T) {
	var plan *Plan
	if _, err := plan.ResolveMapCalloutGeometry("", "", "", Size{}, nil, LayoutContext{}); err == nil || !strings.Contains(err.Error(), "are required") {
		t.Fatalf("nil plan: got %v", err)
	}
	p := &Plan{Document: &Document{}}
	if _, err := p.ResolveMapCalloutGeometry("callout", "pin", "right", Size{Width: 10, Height: 10}, []PinProjection{{Frame: 0, X: 1, Y: 1}}, LayoutContext{CanvasWidth: 100, CanvasHeight: 100}); err == nil || !strings.Contains(err.Error(), "not admitted") {
		t.Fatalf("unadmitted callout: got %v", err)
	}
	if err := validateCalloutCanvas(LayoutContext{CanvasWidth: 100, CanvasHeight: 100, SafeInset: 60}); err == nil || !strings.Contains(err.Error(), "canvas geometry") {
		t.Fatalf("invalid canvas: got %v", err)
	}
	bounds, err := calloutProjectionBounds("callout", []PinProjection{{Frame: 0, X: 10, Y: 20}}, LayoutContext{CanvasWidth: 100, CanvasHeight: 100})
	if err != nil || bounds.Width <= 0 || bounds.Height <= 0 {
		t.Fatalf("valid bounds: %+v err=%v", bounds, err)
	}
	if _, err := calloutProjectionBounds("callout", []PinProjection{{Frame: 0, X: 10, Y: 20}, {Frame: 0, X: 20, Y: 20}}, LayoutContext{CanvasWidth: 100, CanvasHeight: 100}); err == nil || !strings.Contains(err.Error(), "unordered") {
		t.Fatalf("unordered projections: got %v", err)
	}
}
