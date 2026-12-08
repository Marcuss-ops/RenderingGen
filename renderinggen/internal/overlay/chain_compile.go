package overlay

// chain_compile.go owns the Multi-Animations Runtime lowering: one
// phrase_chain / image_chain / mixed_chain item becomes N timed layers
// inside the SAME Chronon render pass, each with its own motion.
//
// The producer (BrainRust `coalesce_chained_overlays`, formerly PipelineGen
// CoalesceChainedOverlays) spans the chain from first.Start to last.End and
// rides every segment in Params["chain_segments"]
// (absolute plan microseconds + per-segment text/motion/preset/asset). This
// file never re-derives editorial timing: it offsets each segment against the
// chain window and lowers it through the SAME per-kind compiler a standalone
// item would use.
//
// A chain is one of exactly two choreographies:
//
//   - handoff: independent segment entrances handed off with the chain_camera
//     fly-under dip + fade (compileHandoffChain);
//   - camera pan: the segments become one strip and the strip travels so each
//     segment lands at the centre in turn (compilePanChain).
//
// Both paths share resolveChainSegment, so a segment is decoded, validated and
// turned into the standalone item it was fused from exactly once. The pan
// arithmetic lives in pan_strip.go, the segment wire format in
// chain_segments.go and the chain timeline helpers in chain_pan.go.

import (
	"fmt"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/geofeatures"
)

// compileChainItem validates the chain container (wire format, map contract,
// camera-pan shape) and dispatches it to its one choreography.
func compileChainItem(ri resolvedItem, src *semanticPlan, registry *assetRegistry, geoRegistry *geofeatures.Registry) ([]Layer, error) {
	segments, err := chainSegmentsFor(ri.Item, ri.Params)
	if err != nil {
		return nil, err
	}
	chainMode := strings.TrimSpace(stringParam(ri.Params, "chain_mode", ""))
	if chainMode == "" {
		chainMode = "sequential"
	}
	if chainMode != "sequential" && chainMode != "cumulative" {
		return nil, fmt.Errorf("overlay: chain item %q has unsupported chain_mode %q", ri.Item.ID, chainMode)
	}
	if chainMode == "cumulative" {
		background := stringParam(ri.Params, "chain_background", "")
		if (background != "previous_settled_frame" && background != "previous_settled_png_blurred") ||
			!chainBoolParam(ri.Params, "chain_preserve_timing") ||
			!chainBoolParam(ri.Params, "chain_preserve_motion") {
			return nil, fmt.Errorf("overlay: cumulative chain item %q must declare a supported previous-settled background, preserve_timing, and preserve_motion", ri.Item.ID)
		}
		if background == "previous_settled_png_blurred" {
			blur, err := toFloat(ri.Params["chain_background_blur_px"])
			if err != nil || blur < 6 || blur > maxSingleImageBackdropBlur {
				return nil, fmt.Errorf("overlay: cumulative PNG chain item %q must set chain_background_blur_px within [6,%g]", ri.Item.ID, maxSingleImageBackdropBlur)
			}
		}
	}
	// A chain camera-pan turns the image run into ONE continuous camera move:
	// the segments sit on a strip one canvas apart and the strip travels so each
	// segment lands at the centre in turn. That is the group choreography, not N
	// independent single-image entrances. It is opt-in through the producer's
	// `chain_camera` value and only valid for single-asset image segments.
	panSpec, panMode := chainPanSpecFor(ri.Params)
	if panMode && ri.Kind != KindImageChain {
		return nil, fmt.Errorf("overlay: chain item %q chain_camera %q requires an image_chain", ri.Item.ID, ri.Params["chain_camera"])
	}
	// Maps are standalone by contract. A hand-built mixed/image/text chain
	// carrying a map would lower a georeferenced full-canvas segment inside a
	// container that cannot validate its LOD window; reject it before any
	// layer is produced. A map_chain, conversely, is only valid when every
	// segment actually carries a map.
	mapChain := ri.Kind == KindMapChain
	for n, seg := range segments {
		if !mapChain && seg.Map != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %d carries a map; maps must stay standalone", ri.Item.ID, n)
		}
		if mapChain && seg.Map == nil {
			return nil, fmt.Errorf("overlay: map chain item %q segment %d has no map payload", ri.Item.ID, n)
		}
	}
	if panMode {
		return compilePanChain(ri, src, registry, geoRegistry, segments, panSpec)
	}
	background := stringParam(ri.Params, "chain_background", "")
	blur := 0.0
	if background == "previous_settled_png_blurred" {
		blur, _ = toFloat(ri.Params["chain_background_blur_px"])
	}
	return compileHandoffChain(ri, src, registry, geoRegistry, segments, chainMode == "cumulative", background == "previous_settled_png_blurred", blur)
}

func chainBoolParam(params map[string]any, key string) bool {
	value, ok := params[key].(bool)
	return ok && value
}

// resolveChainSegment rebuilds one segment as the standalone semantic item it
// was fused from and validates it exactly like a standalone item. This is the
// single per-segment lowering shared by the handoff and pan choreographies;
// only the strip-specific presentation (transition stamp, pan offset) differs
// afterwards.
//
// stripPan clears the segment's own scene camera: the strip owns the camera,
// and a second controller would fight the group track.
func resolveChainSegment(ri resolvedItem, src *semanticPlan, registry *assetRegistry, seg chainSegment, n int, stripPan bool) (resolvedItem, ItemKind, error) {
	if seg.DurationUS <= 0 || seg.StartUS < 0 || seg.StartUS > int64(^uint64(0)>>1)-seg.DurationUS {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d has invalid timing", ri.Item.ID, n)
	}
	segEndUS := seg.StartUS + seg.DurationUS
	chainStartUS, chainEndUS := itemWindowUS(ri.Item)
	if seg.StartUS < chainStartUS || segEndUS > chainEndUS {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d [%d,%d) us escapes the chain window [%d,%d) us", ri.Item.ID, n, seg.StartUS, segEndUS, chainStartUS, chainEndUS)
	}
	start, end := usFrames(seg.StartUS, segEndUS, int64(src.FPSNum), int64(src.FPSDen))
	if end <= start {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d collapses to no frames", ri.Item.ID, n)
	}
	segID := chainSegmentID(ri.Item.ID, n)
	segItem, err := segRIItem(seg, ri.Item, ri.Item.ID, n)
	if err != nil {
		return resolvedItem{}, "", err
	}
	segItem.ID = segID
	segSpec := templateSpecFor(segItem.Template)
	segKind, err := segSpec.resolveKind(segItem.Kind, segID)
	if err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	if strings.TrimSpace(segItem.Template) != "" && !segSpec.Registered {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d names unknown template %q", ri.Item.ID, n, segItem.Template)
	}
	if err := validateTextElementContract(segItem); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	if err := validateSemanticImageLayers(segItem, segKind); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	if err := validateMapContract(segItem, segKind, src.Width, src.Height); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	if isImageKind(segKind) {
		segSpec.Family = PresetImage
	} else if segSpec.Kind == KindPrimitive || segKind == KindNumber || segKind == KindMetricStat || segKind == KindTimelineDate {
		segSpec.Family = PresetText
	}
	segParams := mergeSemanticParams(segItem.Params, segItem.Style)
	segRI := resolvedItem{Item: segItem, Spec: segSpec, Kind: segKind, Params: segParams, Start: start, End: end}
	if preset, err := presetFor(segItem, segSpec); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	} else if preset != "" {
		segRI.PresetID = preset
		def, err := resolveOfficialPreset(preset, string(segSpec.Family))
		if err != nil {
			return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
		}
		segRI.Preset = def
	}
	if err := validateChildCaptionStyles(segItem); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	segHasImage := len(segItem.Assets) > 0
	segHasCaption := itemHasCaption(segItem)
	segParams = segParamsForKind(segParams, segKind, segHasImage, segHasCaption)
	if err := validateTextRuntimeOverrides(segParams, segID, segKind, segRI.PresetID, segHasImage, segHasCaption); err != nil {
		return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
	}
	segRI.Params = segParams
	// A chain owns N independent photos, so a chain-level image_backdrop is
	// projected onto every image segment and blurred behind its own card.
	// A segment that declares its own block keeps it. A camera-pan strip is the
	// set, so no blurred backdrop may ride on any of its members.
	if stripPan && isImageKind(segKind) {
		delete(segParams, "image_backdrop")
		segRI.Params = segParams
	}
	if isMapKind(segKind) {
		resolved, err := resolveMap(segItem.Map, segItem.Assets, src.Width, src.Height, end-start)
		if err != nil {
			return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d resolve: %w", ri.Item.ID, n, err)
		}
		segRI.Map = resolved
	}
	if (isEntityKind(segKind) || (isImageKind(segKind) && segItem.EntityStyleID != "")) && segItem.ImagePresetID != "" && len(segItem.Assets) > 0 {
		def, err := resolveOfficialPreset(segItem.ImagePresetID, string(PresetImage))
		if err != nil {
			return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
		}
		segRI.ImagePreset = def
	}
	return segRI, segKind, nil
}

// compileHandoffChain lowers N independent segment entrances into the same
// pass. Every segment after the first receives the fly-under dip + fade, which
// the daemon executes natively (NativeBlend) or on the CPU fallback.
func compileHandoffChain(ri resolvedItem, src *semanticPlan, registry *assetRegistry, geoRegistry *geofeatures.Registry, segments []chainSegment, cumulative, cumulativePNG bool, cumulativeBlurPx float64) ([]Layer, error) {
	out := make([]Layer, 0, len(segments))
	chainEnd := ri.End
	for n, seg := range segments {
		segRI, segKind, err := resolveChainSegment(ri, src, registry, seg, n, false)
		if err != nil {
			return nil, err
		}
		// An image that introduces a different overlay is the hero of the
		// transition: it fills most of the frame and then settles into the
		// backdrop the next overlay is composed over.
		if cumulativePNG && chainSegmentIsHeroImage(segRI, segments, n) {
			applyChainHeroGeometry(&segRI, src)
		}
		// Lower through the same dispatcher as standalone items (map and
		// entity branches included); segment kinds are never chains, so
		// this recurses at most one level.
		layers, err := compileItem(segRI, src, registry, geoRegistry)
		if err != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
		}
		// A typed date/metric attachment folded onto this card rides the
		// segment's own image and window. The admission stored it under the
		// segment identity, so the same safe-area lowerer that serves a
		// standalone card places it here; the entry transition below then
		// fades the value in together with the card.
		layers, err = appendEditorialAttachmentLayers(segRI, src, layers)
		if err != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
		}
		// The camera passes under between segments: stamp the fly-under
		// dip + fade on every non-first segment's layers so the handoff
		// reads as one continuous shot. The fade is clamped to the
		// segment length so short segments still decode (the daemon
		// clamps degenerate windows to a single-frame cut itself).
		// A map's own camera_move is its entrance animation. Applying the
		// generic fly-under transition to its georeferenced layers compounds
		// a second camera movement and makes the map smear/double during entry.
		if cumulative {
			// Keep each independently compiled overlay visible through the chain
			// end by splitting its entrance animation at the settled frame. For the
			// PNG-backed mode, prepare later captures the settled composition as a
			// transparent asset; the source video/background remains a separate
			// live layer and is never captured.
			for i := range layers {
				if cumulativePNG {
					layers[i].CumulativeSnapshotChainID = ri.Item.ID
					layers[i].CumulativeSnapshotSegmentIndex = n
					layers[i].CumulativeSnapshotStartFrame = segRI.Start
					layers[i].CumulativeSnapshotEndFrame = segRI.End
					layers[i].CumulativeSnapshotStableFrame = layers[i].StartFrame + settledLayerFrame(layers[i])
					layers[i].CumulativeSnapshotBlurPx = cumulativeBlurPx
				}
				live, settled, err := splitSettledLayer(layers[i], chainEnd)
				if err != nil {
					return nil, fmt.Errorf("overlay: chain item %q segment %d settled frame: %w", ri.Item.ID, n, err)
				}
				layers[i] = live
				out = append(out, live)
				if settled != nil {
					out = append(out, *settled)
				}
			}
		} else if n > 0 && !isMapKind(segKind) {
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
		if !cumulative {
			out = append(out, layers...)
		}
	}
	return out, nil
}

// splitSettledLayer keeps the authored entrance through the last stable frame,
// then adds an immutable static layer through chainEnd. Track keys remain
// segment-relative on the live layer and become a one-key hold on the frozen
// copy. Text selectors are removed from the copy so it represents the fully
// settled text. A video/background layer is never passed here: this operates
// only on the independently compiled overlay layers.
func splitSettledLayer(layer Layer, chainEnd int64) (Layer, *Layer, error) {
	if layer.DurationFrames <= 0 {
		return Layer{}, nil, fmt.Errorf("layer %q has no visible frames", layer.ID)
	}
	settledLocal := settledLayerFrame(layer)
	if settledLocal < 1 {
		settledLocal = 1
	}
	settledAt := layer.StartFrame + settledLocal
	if settledAt >= chainEnd {
		layer.TransitionIn = nil
		return layer, nil, nil
	}
	if settledLocal >= layer.DurationFrames {
		settledLocal = layer.DurationFrames - 1
		settledAt = layer.StartFrame + settledLocal
	}
	if settledLocal <= 0 || settledAt >= chainEnd {
		layer.TransitionIn = nil
		return layer, nil, nil
	}

	live := layer
	live.DurationFrames = settledLocal
	live.TransitionIn = nil
	if live.Animation != nil {
		tracks := make([]AnimationTrack, 0, len(live.Animation.Tracks))
		for _, track := range live.Animation.Tracks {
			cropped := track
			cropped.Keyframes = framesBefore(track.Keyframes, settledLocal)
			if len(cropped.Keyframes) == 0 {
				cropped.Keyframes = []AnimationKeyframe{{Frame: 0, Value: valueAtFrame(track.Keyframes, settledLocal-1)}}
			}
			tracks = append(tracks, cropped)
		}
		live.Animation = &LayerAnimation{Tracks: tracks}
	}
	live.EffectParamTracks = freezeEffectTracksBefore(live.EffectParamTracks, settledLocal)

	settled := layer
	settled.ID = layer.ID + "__cumulative_settled"
	settled.StartFrame = settledAt
	settled.DurationFrames = chainEnd - settledAt
	settled.TransitionIn = nil
	settled.TextAnimators = nil
	settled.EffectParamTracks = freezeEffectTracks(layer.EffectParamTracks, settledLocal)
	if layer.Animation != nil {
		tracks := make([]AnimationTrack, 0, len(layer.Animation.Tracks))
		for _, track := range layer.Animation.Tracks {
			tracks = append(tracks, AnimationTrack{
				Property: track.Property,
				Easing:   track.Easing,
				Keyframes: []AnimationKeyframe{{
					Frame: 0,
					Value: valueAtFrame(track.Keyframes, settledLocal),
				}},
			})
		}
		settled.Animation = &LayerAnimation{Tracks: tracks}
	}
	return live, &settled, nil
}

// settledLayerFrame returns the last keyframe before a layer starts fading out,
// or its final animated frame when the authored motion has no fade-out.
func settledLayerFrame(layer Layer) int64 {
	settled := layer.DurationFrames - 1
	if layer.Animation == nil {
		return settled
	}
	for _, track := range layer.Animation.Tracks {
		if track.Property != "opacity" || len(track.Keyframes) < 2 {
			continue
		}
		for i := 1; i < len(track.Keyframes); i++ {
			previous, previousOK := numericKeyframe(track.Keyframes[i-1].Value)
			current, currentOK := numericKeyframe(track.Keyframes[i].Value)
			if previousOK && currentOK && previous > 0.001 && current < previous-0.001 {
				settled = track.Keyframes[i-1].Frame
			}
		}
	}
	return settled
}

func framesBefore(keyframes []AnimationKeyframe, end int64) []AnimationKeyframe {
	out := make([]AnimationKeyframe, 0, len(keyframes))
	for _, keyframe := range keyframes {
		if keyframe.Frame < end {
			out = append(out, keyframe)
		}
	}
	return out
}

func valueAtFrame(keyframes []AnimationKeyframe, frame int64) any {
	if len(keyframes) == 0 {
		return nil
	}
	chosen := keyframes[0]
	for _, keyframe := range keyframes {
		if keyframe.Frame > frame {
			break
		}
		chosen = keyframe
	}
	return chosen.Value
}

func numericKeyframe(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	default:
		return 0, false
	}
}

func freezeEffectTracks(tracks []LayerEffectParamTrack, frame int64) []LayerEffectParamTrack {
	out := make([]LayerEffectParamTrack, len(tracks))
	for i, track := range tracks {
		out[i] = track
		out[i].Keyframes = []AnimationKeyframe{{Frame: 0, Value: valueAtFrame(track.Keyframes, frame)}}
	}
	return out
}

func freezeEffectTracksBefore(tracks []LayerEffectParamTrack, end int64) []LayerEffectParamTrack {
	out := make([]LayerEffectParamTrack, len(tracks))
	for i, track := range tracks {
		out[i] = track
		out[i].Keyframes = framesBefore(track.Keyframes, end)
		if len(out[i].Keyframes) == 0 {
			out[i].Keyframes = []AnimationKeyframe{{Frame: 0, Value: valueAtFrame(track.Keyframes, end-1)}}
		}
	}
	return out
}

// chainSegmentIsHeroImage reports whether an image segment introduces a
// different overlay in a settled-backdrop chain. Captioned cards and image
// composites keep their authored card geometry: their caption and components
// are laid out against that box, while a plain photo has no such contract and
// can fill the frame.
func chainSegmentIsHeroImage(segRI resolvedItem, segments []chainSegment, index int) bool {
	if !isImageKind(segRI.Kind) || itemHasCaption(segRI.Item) || len(segRI.Item.ImageLayers) > 0 {
		return false
	}
	if index+1 >= len(segments) {
		return false
	}
	nextKind, _, err := segmentIdentity(segments[index+1], segRI.Item.ID, index+1)
	if err != nil {
		return false
	}
	// Only a non-image successor turns the photo into the backdrop. Two images
	// are the normal image run, not a transition.
	return !isImageKind(ItemKind(nextKind))
}

// chainHeroImagePercent samples the deterministic hero size: 75..100% of the
// visible frame. It is derived from the plan/video/item identity like the other
// runtime randomizations, so a re-render of the same plan produces the same
// frame instead of a new crop on every attempt.
const (
	chainHeroPercentMin   = 75
	chainHeroPercentRange = 26
)

func chainHeroImagePercent(src *semanticPlan, itemID string) int {
	if src == nil {
		return chainHeroPercentMin
	}
	return chainHeroPercentMin + int(styleHash("chain_hero_image", src.PlanID, src.VideoID, itemID, chainHeroPercentRange))
}

// applyChainHeroGeometry makes the photo occupy a random 75..100% of the frame
// with cover-crop, centred. The authorial image backdrop is dropped: the hero
// plays over the live video, then becomes the (blurred) backdrop of the next
// overlay through the settled-prefix snapshot.
func applyChainHeroGeometry(ri *resolvedItem, src *semanticPlan) {
	if ri == nil || src == nil || src.Width <= 0 || src.Height <= 0 {
		return
	}
	percent := chainHeroImagePercent(src, ri.Item.ID)
	ri.Params["width"] = float64(max(1, src.Width*percent/100))
	ri.Params["height"] = float64(max(1, src.Height*percent/100))
	ri.Params["fit"] = FitCover
	ri.Params["position_x"] = 0.0
	ri.Params["position_y"] = 0.0
	delete(ri.Params, "image_backdrop")
}

// chainHandoffFadeFrames is the 12-frame-at-24fps fly-under duration clamped to
// the segment so a short segment still decodes.
func chainHandoffFadeFrames(fpsNum, fpsDen, segFrames int64) int64 {
	fadeFrames := int64(12)
	if fpsNum > 0 && fpsDen > 0 {
		fadeFrames = fpsNum * 12 / 24 / fpsDen
		if fadeFrames < 6 {
			fadeFrames = 6
		}
		if fadeFrames > 24 {
			fadeFrames = 24
		}
	}
	if fadeFrames > segFrames {
		fadeFrames = segFrames
	}
	return fadeFrames
}

// compilePanChain lowers the chain as ONE camera-pan strip. Segments must be
// single-asset image segments; each member's arrival is its own segment start,
// so the strip reaches the centre exactly when that segment begins.
func compilePanChain(ri resolvedItem, src *semanticPlan, registry *assetRegistry, geoRegistry *geofeatures.Registry, segments []chainSegment, panSpec cameraPanSpec) ([]Layer, error) {
	// One canvas step per member keeps the strip glued to the same
	// constant-speed move in every direction (panStripArrivals owns the
	// spacing and the single-asset admission of each member).
	panSpacing, panArrivals, err := panStripArrivals(ri, src, segments, panSpec)
	if err != nil {
		return nil, err
	}
	// No blurred backdrop on a camera-pan chain. Chronon's software blur
	// pass leaves the blurred surface bound to the next image node: the
	// incoming card then renders the backdrop's asset instead of its own
	// (verified at frame 50 with a 1920x1080 blurred layer). The strip is
	// the set; an explicit block is stripped before the segment compiles.
	delete(ri.Params, "image_backdrop")
	chainFrames := ri.End - ri.Start
	clampPanArrivals(panArrivals, chainFrames)
	// One strip for every member: the choreography and the residency windows
	// come from the same panStrip, so a member can never be retired before the
	// keyframe that moves it has finished.
	strip := buildPanStrip(panArrivals, len(segments), chainFrames)
	pan := chainPanTrack(strip, panSpacing, panSpec)
	panStarts, panEnds := strip.windows()

	// Pan members are laid out on the strip with their authored box, exactly as
	// the historical compile-then-fit flow did, and the probed aspect is applied
	// after the strip has placed them. That order is not cosmetic: the caption
	// is unlinked screen-space text pinned to the resting slot, so fitting first
	// would move it, while fitting afterwards keeps the shipped window/position.
	// overlay still owns the fit; the processor only hands over the numbers.
	blind := *src
	blind.assetSizes = nil

	// A typed date/metric folded onto a segment is pinned to THAT segment: it
	// rides the segment's strip slot and travel track, and lives for the
	// segment's own window. The strip is compiled blind and fitted as a whole
	// after the presentation, so the attachment is placed afterwards, against
	// the parent's final box instead of the authored one.
	type panPinnedAttachment struct {
		ri          resolvedItem
		parentIndex int
		firstLayer  int
		layerCount  int
		offset      float64
		start       int64
		end         int64
	}
	var pinnedAttachments []panPinnedAttachment

	out := make([]Layer, 0, len(segments))
	for n, seg := range segments {
		segRI, _, err := resolveChainSegment(ri, src, registry, seg, n, true)
		if err != nil {
			return nil, err
		}
		// Lower through the same dispatcher as standalone items (map and
		// entity branches included); segment kinds are never chains, so
		// this recurses at most one level.
		layers, err := compileItem(segRI, &blind, registry, geoRegistry)
		if err != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
		}
		attachmentParent := -1
		if len(blind.editorialAttachments[segRI.Item.ID]) > 0 {
			attachmentParent = editorialAttachmentParentIndex(layers)
			if attachmentParent < 0 {
				return nil, fmt.Errorf("overlay: chain item %q segment %d: editorial attachments have no sized parent image", ri.Item.ID, n)
			}
		}
		offset := float64(n) * panSpacing * panSpec.layoutSign
		firstLayer := len(out)
		for i := range layers {
			// Images (and their card decorations) live on the strip for the
			// whole chain; a caption only exists during its own segment, so it
			// appears exactly when its image reaches the centre and cannot sit
			// on a neighbouring standalone overlay for the rest of the run.
			isCaption := layers[i].CaptionForImageID != ""
			// A member exists only while the camera can see it (plus the
			// travel overlap with its neighbour), so Chronon never has to keep
			// three full-size off-canvas surfaces resident for the whole
			// chain. Members overlap for the whole handoff: the outgoing image
			// is still on screen while the incoming one travels in, so the
			// chain never falls back to the bare background.
			start, end := panMemberWindow(ri.Start, ri.End, segRI.Start, segRI.End, ri.Start+panStarts[n], ri.Start+panEnds[n], isCaption)
			layers[i].StartFrame = start
			layers[i].DurationFrames = end - start
			if isCaption {
				presentPanCaptionLayer(&layers[i])
			} else {
				presentPanImageLayer(&layers[i], panSpec.axis, offset, pan, chainFrames)
			}
			layers[i].TextAnimators = nil
			// A projected image gets a tight producer surface; a flat screen-
			// space animated image is forced to a full-canvas surface by the
			// native video lane, and two of those exhaust the graph slots.
			layers[i].Enable3D = false
			layers[i].TransitionIn = nil
		}
		out = append(out, layers...)
		if attachmentParent >= 0 {
			parent := out[firstLayer+attachmentParent]
			pinnedAttachments = append(pinnedAttachments, panPinnedAttachment{
				ri: segRI, parentIndex: firstLayer + attachmentParent,
				firstLayer: firstLayer, layerCount: len(layers),
				offset: offset, start: parent.StartFrame,
				end: parent.StartFrame + parent.DurationFrames,
			})
		}
	}
	if src.assetSizes != nil {
		strip := &Plan{Canvas: Canvas{Width: src.Width, Height: src.Height}, Layers: out}
		if _, err := FitImageLayersToSizes(strip, src.assetSizes); err != nil {
			return nil, fmt.Errorf("overlay: chain item %q camera-pan fit: %w", ri.Item.ID, err)
		}
		out = strip.Layers
	}
	// Now that the strip has its final geometry, pin each admitted attachment to
	// its segment. The value is measured against the parent at rest (the pan
	// presentation already added the strip slot, so it is undone here) and then
	// presented exactly like the member it belongs to: same slot, same eased
	// travel track, same residency. That is the whole pinning rule — the date
	// can never drift off its own card, and it never outlives the segment.
	for _, pinned := range pinnedAttachments {
		parent := out[pinned.parentIndex]
		if len(parent.ChainPanOffset) == 2 {
			parent.Position = []float64{
				parent.Position[0] - parent.ChainPanOffset[0],
				parent.Position[1] - parent.ChainPanOffset[1],
			}
			parent.ChainPanOffset = nil
		}
		// The copy keeps the attachment append from writing over the next
		// member's window of the strip slice.
		segmentLayers := append([]Layer(nil), out[pinned.firstLayer:pinned.firstLayer+pinned.layerCount]...)
		lowered, err := appendEditorialAttachmentLayersWithParent(pinned.ri, src, segmentLayers, &parent)
		if err != nil {
			return nil, fmt.Errorf("overlay: chain item %q segment %q: %w", ri.Item.ID, pinned.ri.Item.ID, err)
		}
		for index := pinned.layerCount; index < len(lowered); index++ {
			layer := lowered[index]
			start, end := layer.StartFrame, layer.StartFrame+layer.DurationFrames
			if start < pinned.start {
				start = pinned.start
			}
			if end > pinned.end {
				end = pinned.end
			}
			if end <= start {
				return nil, fmt.Errorf("overlay: chain item %q attachment %q has no frames inside its segment's strip window", ri.Item.ID, layer.ID)
			}
			layer.StartFrame, layer.DurationFrames = start, end-start
			presentPanImageLayer(&layer, panSpec.axis, pinned.offset, pan, chainFrames)
			layer.TextAnimators = nil
			layer.Enable3D = false
			layer.TransitionIn = nil
			out = append(out, layer)
		}
	}
	// The strip is one overlapping full-canvas choreography: the processor
	// must not route it through the native residency gate. Record the
	// capability explicitly instead of leaving the processor to infer it from
	// transient layer metadata.
	src.features.overlappingFullCanvasStrip = true
	return out, nil
}

// panStripArrivals projects the chain segments onto the strip: one canvas step
// per member so the travel speed is the same in every direction, and each
// member's own start becomes its arrival.
func panStripArrivals(ri resolvedItem, src *semanticPlan, segments []chainSegment, panSpec cameraPanSpec) (float64, []int64, error) {
	panSpacing := float64(src.Width)
	if panSpec.axis == "y" {
		panSpacing = float64(src.Height)
	}
	arrivals := make([]int64, len(segments))
	for n, seg := range segments {
		kind, _, err := segmentIdentity(seg, ri.Item.ID, n)
		if err != nil {
			return 0, nil, err
		}
		if !isImageKind(ItemKind(kind)) || len(seg.Assets) != 1 || len(seg.ImageLayers) != 0 || seg.Map != nil {
			return 0, nil, fmt.Errorf("overlay: chain item %q segment %d cannot join a camera pan: it must be a single-asset image segment", ri.Item.ID, n)
		}
		startFrame, _ := usFrames(seg.StartUS, seg.StartUS+seg.DurationUS, int64(src.FPSNum), int64(src.FPSDen))
		arrivals[n] = startFrame - ri.Start
		if arrivals[n] < 0 {
			arrivals[n] = 0
		}
	}
	return panSpacing, arrivals, nil
}

// clampPanArrivals makes the arrivals monotonic and keeps every one inside the
// chain window, so a hand-authored segment collision can never invert a move or
// park a member past the item end.
func clampPanArrivals(arrivals []int64, chainFrames int64) {
	for n := 1; n < len(arrivals); n++ {
		if arrivals[n] <= arrivals[n-1] {
			arrivals[n] = arrivals[n-1] + 1
		}
		if chainFrames > 1 && arrivals[n] >= chainFrames {
			arrivals[n] = chainFrames - 1
		}
	}
}

// panMemberWindow resolves one member's [start,end) residency. Images hold the
// strip window so the handoff never falls back to the bare background; a
// caption exists only for its own segment and must be gone before its image's
// surface is retired, because ending both on the same frame is the native
// residency race this trim exists to avoid.
func panMemberWindow(itemStart, itemEnd, segStart, segEnd, windowStart, windowEnd int64, caption bool) (int64, int64) {
	if windowStart < itemStart {
		windowStart = itemStart
	}
	if windowEnd > itemEnd {
		windowEnd = itemEnd
	}
	if windowEnd <= windowStart {
		windowEnd = windowStart + 1
	}
	if !caption {
		return windowStart, windowEnd
	}
	captionStart, captionEnd := segStart, segEnd
	if captionEnd > itemEnd {
		captionEnd = itemEnd
	}
	if captionEnd > windowEnd {
		captionEnd = windowEnd
	}
	if captionEnd-captionStart > 2 {
		captionEnd -= 2
	}
	if captionEnd <= captionStart {
		captionEnd = captionStart + 1
	}
	return captionStart, captionEnd
}

// presentPanImageLayer places one strip member: the shared travel offset, the
// shared position track rebased onto the member's own start, and the strip
// translation the processor uses to keep a fitted caption aligned.
func presentPanImageLayer(layer *Layer, axis string, offset float64, pan AnimationTrack, chainFrames int64) {
	layer.Position = offsetChainPosition(layer.Position, axis, offset)
	// Chronon evaluates a layer's tracks in layer-local frames; the shared
	// strip track is authored on the chain timeline, so shift it back by this
	// member's start before attaching it.
	layer.Animation = rebaseLayerAnimation(panAnimation(pan, chainFrames, axis, nil), layer.StartFrame)
	if layer.Animation != nil {
		tracks := layer.Animation.Tracks[:0]
		for _, track := range layer.Animation.Tracks {
			if track.Property != "opacity" {
				tracks = append(tracks, track)
			}
		}
		layer.Animation.Tracks = tracks
	}
	// No opacity gate on a moving member: Chronon's software dirty-rect pass
	// can composite only part of the previous frame while the opacity and
	// position tracks are both live, tearing the card across the move. The next
	// card peeking at the canvas edge is the strip, not a bug.
	layer.ChainPanOffset = []float64{0, 0}
	if axis == "y" {
		layer.ChainPanOffset[1] = offset
	} else {
		layer.ChainPanOffset[0] = offset
	}
}

// presentPanCaptionLayer keeps a caption at its segment's resting slot: it is
// already centred when its image arrives and never needs a full-canvas moving
// text surface, which Chronon can release late while the composite still
// samples it. A pre-start layer is sampled at local frame 0, so the one-frame
// opacity ramp is what keeps it invisible before its own segment.
func presentPanCaptionLayer(layer *Layer) {
	layer.Position = append([]float64(nil), layer.Position...)
	captionLast := layer.DurationFrames - 1
	if captionLast < 1 {
		captionLast = 1
	}
	layer.Animation = &LayerAnimation{Tracks: []AnimationTrack{{
		Property: "opacity",
		Keyframes: []AnimationKeyframe{
			{Frame: 0, Value: 0.0},
			{Frame: 1, Value: 1.0},
			{Frame: captionLast, Value: 1.0},
		},
	}}}
	layer.ChainPanOffset = nil
	layer.CaptionForImageID = ""
}
