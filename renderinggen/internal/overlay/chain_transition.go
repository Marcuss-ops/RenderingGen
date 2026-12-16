package overlay

import "fmt"

// appendCumulativeChainLayers keeps each independently compiled overlay visible
// through the chain end by splitting its entrance animation at the settled
// frame. For the PNG-backed mode, prepare later captures the settled
// composition as a transparent asset; the source video/background remains a
// separate live layer and is never captured.
func appendCumulativeChainLayers(out, layers []Layer, itemID string, segRI resolvedItem, n int, cumulativePNG bool, cumulativeBlurPx float64, chainEnd int64) ([]Layer, error) {
	for i := range layers {
		if cumulativePNG {
			layers[i].CumulativeSnapshotChainID = itemID
			layers[i].CumulativeSnapshotSegmentIndex = n
			layers[i].CumulativeSnapshotStartFrame = segRI.Start
			layers[i].CumulativeSnapshotEndFrame = segRI.End
			layers[i].CumulativeSnapshotStableFrame = layers[i].StartFrame + settledLayerFrame(layers[i])
			layers[i].CumulativeSnapshotBlurPx = cumulativeBlurPx
		}
		live, settled, err := splitSettledLayer(layers[i], chainEnd)
		if err != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %d settled frame: %w", itemID, n, err)
		}
		out = append(out, live)
		if settled != nil {
			out = append(out, *settled)
		}
	}
	return out, nil
}

// applyChainHandoffTransition stamps the fly-under dip + fade on every
// non-first non-map segment; a map's own camera_move is its entrance animation.
func applyChainHandoffTransition(layers []Layer, segRI resolvedItem, segKind ItemKind, n int, src *semanticPlan) {
	if n <= 0 || isMapKind(segKind) {
		return
	}
	fadeFrames := chainHandoffFadeFrames(int64(src.FPSNum), int64(src.FPSDen), segRI.End-segRI.Start)
	for i := range layers {
		layers[i].TransitionIn = &LayerTransition{
			ID: "fly_under_fade", Kind: "fly_under_fade",
			DurationFrames: fadeFrames, Direction: "up",
			Easing: "in_out_cubic",
			Params: map[string]any{"dip_px": 60.0},
		}
	}
}
