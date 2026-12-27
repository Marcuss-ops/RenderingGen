package overlay

import (
	"fmt"
	"strings"
)

// compileClipTransitionItem lowers the asset-less cut transitions beyond the
// light-leak family to a full-canvas shape whose opacity peaks over the cut.
// The two supported families are closed and validated fail-closed:
//
//	flash        — white full-frame peak
//	dip_to_black — black full-frame peak
//
// Both use the same 0 -> 1 -> 0 opacity envelope so the decoded luma changes
// at the cut and the visual evidence gate can measure it.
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
	var fill []float64
	switch family {
	case "flash":
		fill = []float64{1, 1, 1, 1}
	case "dip_to_black":
		fill = []float64{0, 0, 0, 1}
	case "":
		return nil, fmt.Errorf("overlay: clip transition item %q requires transition_type (flash or dip_to_black)", ri.Item.ID)
	default:
		return nil, fmt.Errorf("overlay: clip transition item %q has unsupported transition_type %q (supported: flash, dip_to_black)", ri.Item.ID, family)
	}
	if len(ri.Item.Assets) > 0 {
		return nil, fmt.Errorf("overlay: clip transition item %q must not carry asset_refs", ri.Item.ID)
	}
	durationFrames := ri.End - ri.Start
	if durationFrames <= 0 {
		return nil, fmt.Errorf("overlay: clip transition item %q has an empty window", ri.Item.ID)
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
		Size:           []float64{float64(src.Width), float64(src.Height)},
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
