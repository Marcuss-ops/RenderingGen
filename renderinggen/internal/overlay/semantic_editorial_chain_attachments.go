package overlay

// semantic_editorial_chain_attachments.go owns the ONE spelling of a chain
// segment's renderer identity and the resolution of a composition member that
// names one.
//
// A fused chain is lowered as N segments inside a single item, and every
// segment shares the chain's item id for layer addressing except for this
// suffix: `<chain-item-id>:seg<index>`. Per-segment `resolvedItem`s carry that
// identity, so an editorial composition can address exactly one segment. The
// entity attachment admission and the chain lowering both resolve through this
// file, which keeps the producer's spelling, the admission lookup and the
// per-segment lowering from drifting apart.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/timewindow"
)

// chainSegmentIDSuffix separates a chain item's id from the segment index.
const chainSegmentIDSuffix = ":seg"

// chainSegmentID is the identity of segment `index` of `chainID`.
func chainSegmentID(chainID string, index int) string {
	return fmt.Sprintf("%s%s%d", chainID, chainSegmentIDSuffix, index)
}

// splitChainSegmentID parses `<chain-id>:seg<index>`. The suffix is matched on
// the last occurrence so an item id that itself contains ":seg" still resolves.
func splitChainSegmentID(memberID string) (string, int, bool) {
	position := strings.LastIndex(memberID, chainSegmentIDSuffix)
	if position <= 0 {
		return "", 0, false
	}
	index, err := strconv.Atoi(memberID[position+len(chainSegmentIDSuffix):])
	if err != nil || index < 0 {
		return "", 0, false
	}
	return memberID[:position], index, true
}

// attachmentParentItem resolves the item a composition member names. A member
// names either an existing item or one segment of a chain item; for a segment
// the returned item is the segment projected onto the item fields the
// attachment admission reads (identity, scene, label, motion, window, assets
// and image layers), so the parent checks stay one implementation.
//
// A camera-pan segment is admitted like any other: the pan lowering pins the
// attachment to that segment (its strip slot and its own window), so the value
// travels with the card instead of hanging off a resting box.
func attachmentParentItem(src *semanticPlan, memberID string) (semanticItem, bool, error) {
	if parent, found := semanticItemByID(src.Items, memberID); found {
		return parent, true, nil
	}
	chainID, index, ok := splitChainSegmentID(memberID)
	if !ok {
		return semanticItem{}, false, nil
	}
	chain, found := semanticItemByID(src.Items, chainID)
	if !found || !isChainKind(ItemKind(chain.Kind)) {
		return semanticItem{}, false, nil
	}
	segments, err := chainSegmentsFor(chain, chain.Params)
	if err != nil {
		return semanticItem{}, false, fmt.Errorf("entity attachment member %q: %w", memberID, err)
	}
	if index >= len(segments) {
		return semanticItem{}, false, nil
	}
	segment := segments[index]
	if !(timewindow.Span{StartUS: segment.StartUS, DurationUS: segment.DurationUS}).Valid() {
		return semanticItem{}, false, nil
	}
	startUS, durationUS := segment.StartUS, segment.StartUS+segment.DurationUS
	parent := chain
	parent.ID = memberID
	parent.EntityID = strings.TrimSpace(segment.EntityID)
	parent.EntityRef = nil
	parent.Kind = segment.Kind
	parent.Template = segment.TemplateID
	parent.PresetID = segment.PresetID
	parent.Text = segment.Text
	parent.MotionID = segment.MotionID
	parent.StartMS = startUS / 1000
	parent.EndMS = (durationUS + 999) / 1000
	parent.StartUS = &startUS
	parent.DurationUS = &durationUS
	parent.Params = segment.Params
	parent.Style = segment.Style
	parent.Assets = append([]SemanticAssetRef(nil), segment.Assets...)
	if len(parent.Assets) == 0 && strings.TrimSpace(segment.AssetID) != "" {
		// A segment may name one of the chain-level assets instead of carrying
		// its own list; the chain lowering resolves the same fallback.
		for _, ref := range chain.Assets {
			if ref.ID == strings.TrimSpace(segment.AssetID) {
				parent.Assets = append(parent.Assets, ref)
			}
		}
	}
	parent.ImageLayers = append([]SemanticImageLayer(nil), segment.ImageLayers...)
	return parent, true, nil
}
