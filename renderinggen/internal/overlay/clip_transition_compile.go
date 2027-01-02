package overlay

import (
	"fmt"
	"math"
	"strings"
)

// compileClipTransitionItem lowers the asset-less cut transitions beyond the
// light-leak family. The supported families are closed and validated
// fail-closed:
//
//	flash        — white full-frame peak
//	dip_to_black — black full-frame peak
//	whip_pan     — horizontally blurred streak plate sweeping across the cut
//	zoom_through — concentric disks expanding through the cut with radial blur
//
// flash and dip_to_black use a 0 -> 1 -> 0 opacity envelope so the decoded luma
// changes at the cut and the visual evidence gate can measure it. whip_pan and
// zoom_through use a plateau around the cut frame plus position/scale motion
// and one native GPU blur effect per layer.
func compileClipTransitionItem(ri resolvedItem, src *semanticPlan) ([]Layer, error) {
	family := ""
	if ri.Params != nil {
		if raw, ok := ri.Params["transition_type"]; ok {
			value, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("overlay: clip transition item %q transition_type must be a string", ri.Item.ID)
			}
			family = strings.ToLower(strings.TrimSpace(value))
		}
	}
	switch family {
	case "flash", "dip_to_black", "whip_pan", "zoom_through":
	case "":
		return nil, fmt.Errorf("overlay: clip transition item %q requires transition_type (flash, dip_to_black, whip_pan or zoom_through)", ri.Item.ID)
	default:
		return nil, fmt.Errorf("overlay: clip transition item %q has unsupported transition_type %q (supported: flash, dip_to_black, whip_pan, zoom_through)", ri.Item.ID, family)
	}
	if len(ri.Item.Assets) > 0 {
		return nil, fmt.Errorf("overlay: clip transition item %q must not carry asset_refs", ri.Item.ID)
	}
	durationFrames := ri.End - ri.Start
	if durationFrames <= 0 {
		return nil, fmt.Errorf("overlay: clip transition item %q has an empty window", ri.Item.ID)
	}
	width, height := float64(src.Width), float64(src.Height)
	switch family {
	case "whip_pan":
		return []Layer{compileWhipPanTransition(ri, width, height, durationFrames)}, nil
	case "zoom_through":
		return compileZoomThroughTransition(ri, width, height, durationFrames), nil
	}
	var fill []float64
	if family == "flash" {
		fill = []float64{1, 1, 1, 1}
	} else {
		fill = []float64{0, 0, 0, 1}
	}
	mid := durationFrames / 2
	keyframes := []AnimationKeyframe{
		{Frame: 0, Value: 0.0},
		{Frame: mid, Value: 1.0},
		{Frame: durationFrames, Value: 0.0},
	}
	layer := Layer{
		ID:             ri.Item.ID,
		Type:           "shape",
		Position:       []float64{0, 0},
		Size:           []float64{width, height},
		ScreenSpace:    true,
		StartFrame:     ri.Start,
		DurationFrames: durationFrames,
		Shape:          &LayerShape{Type: "rect", Fill: fill},
		Animation: &LayerAnimation{Tracks: []AnimationTrack{{
			Property:  "opacity",
			Easing:    "linear",
			Keyframes: keyframes,
		}}},
	}
	return []Layer{layer}, nil
}

// transitionPlateauOpacity returns the 0 -> 1 -> 1 -> 0 envelope used by the
// motion transitions: the plate is fully opaque around the cut frame.
func transitionPlateauOpacity(durationFrames int64) []AnimationKeyframe {
	mid := durationFrames / 2
	if durationFrames < 4 {
		return []AnimationKeyframe{
			{Frame: 0, Value: 0.0},
			{Frame: mid, Value: 1.0},
			{Frame: durationFrames, Value: 0.0},
		}
	}
	rise := durationFrames / 4
	fall := durationFrames - rise
	return []AnimationKeyframe{
		{Frame: 0, Value: 0.0},
		{Frame: rise, Value: 1.0},
		{Frame: fall, Value: 1.0},
		{Frame: durationFrames, Value: 0.0},
	}
}

// compileWhipPanTransition builds one wide rect plate with a soft light band
// (three-stop linear gradient: transparent -> light -> transparent), a
// horizontal directional blur and a linear horizontal sweep through the cut
// frame. The plate is 1.6x the canvas width so it always covers the canvas
// while it sweeps +/-0.28 canvas widths. Chronon's native GPU shape lane only
// accepts solid fills or a linear gradient with 2..3 stops, so the previous
// multi-stop band pattern failed with "no legacy-node fallback attached"; the
// blur turns the single band into the whip-pan streak.
func compileWhipPanTransition(ri resolvedItem, width, height float64, durationFrames int64) Layer {
	stops := []LayerGradientStop{
		{Position: 0, Color: []float64{1, 1, 1, 0}},
		{Position: 0.5, Color: []float64{0.86, 0.92, 1, 1}},
		{Position: 1, Color: []float64{1, 1, 1, 0}},
	}
	gradient := &LayerGradient{Type: "linear", ColorStops: stops}
	plateWidth := width * 1.6
	sweep := width * 0.28
	mid := durationFrames / 2
	positionKeys := []AnimationKeyframe{
		{Frame: 0, Value: -sweep},
		{Frame: mid, Value: 0.0},
		{Frame: durationFrames, Value: sweep},
	}
	return Layer{
		ID:             ri.Item.ID,
		Type:           "shape",
		Position:       []float64{0, 0},
		Size:           []float64{plateWidth, height},
		ScreenSpace:    true,
		StartFrame:     ri.Start,
		DurationFrames: durationFrames,
		Shape:          &LayerShape{Type: "rect", Fill: gradient},
		Effects: []LayerEffect{{
			Type: "directional_blur",
			Params: map[string]any{
				"angle":   0.0,
				"length":  56.0,
				"samples": 24,
			},
		}},
		Animation: &LayerAnimation{Tracks: []AnimationTrack{
			{
				Property:  "opacity",
				Easing:    "linear",
				Keyframes: transitionPlateauOpacity(durationFrames),
			},
			{
				Property:  "position_x",
				Easing:    "linear",
				Keyframes: positionKeys,
			},
		}},
	}
}

// compileZoomThroughTransition builds one white disk (canvas-diagonal sized,
// centred on the canvas) that starts small, reaches the canvas size at the cut
// frame and keeps expanding past the corners. A native gaussian blur turns the
// expanding rim into a soft round bloom. The radial blur was tried first, but
// on the small early/late scales it clamps at the layer quad edge and paints a
// visible square halo around the disk; the gaussian blur stays circular at
// every scale while keeping the bloom on the native GPU lane.
func compileZoomThroughTransition(ri resolvedItem, width, height float64, durationFrames int64) []Layer {
	diagonal := math.Sqrt(width*width + height*height)
	diameter := diagonal * 1.04
	mid := durationFrames / 2
	scaleKeys := []AnimationKeyframe{
		{Frame: 0, Value: 0.12},
		{Frame: mid, Value: 1.0},
		{Frame: durationFrames, Value: 1.5},
	}
	return []Layer{{
		ID:             ri.Item.ID,
		Type:           "shape",
		Position:       []float64{(width - diameter) * 0.5, (height - diameter) * 0.5},
		Size:           []float64{diameter, diameter},
		Scale:          []float64{1, 1},
		ScreenSpace:    true,
		StartFrame:     ri.Start,
		DurationFrames: durationFrames,
		Shape:          &LayerShape{Type: "ellipse", Fill: []float64{1, 1, 1, 1}},
		Effects: []LayerEffect{{
			Type: "gaussian_blur",
			Params: map[string]any{
				"radius": 18.0,
			},
		}},
		Animation: &LayerAnimation{Tracks: []AnimationTrack{
			{
				Property:  "opacity",
				Easing:    "linear",
				Keyframes: transitionPlateauOpacity(durationFrames),
			},
			{
				Property:  "scale_x",
				Easing:    "linear",
				Keyframes: scaleKeys,
			},
			{
				Property:  "scale_y",
				Easing:    "linear",
				Keyframes: scaleKeys,
			},
		}},
	}}
}
