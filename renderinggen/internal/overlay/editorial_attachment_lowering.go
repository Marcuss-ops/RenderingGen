package overlay

import (
	"fmt"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

// appendEditorialAttachmentLayers consumes admitted typed date/metric
// attachments only after their parent image has final compile geometry. The
// attachment planner supplies measured boxes to the shared safe-area resolver;
// the returned bounds are then written into the Chronon text layer itself.
func appendEditorialAttachmentLayers(ri resolvedItem, src *semanticPlan, layers []Layer) ([]Layer, error) {
	return appendEditorialAttachmentLayersWithParent(ri, src, layers, nil)
}

// appendEditorialAttachmentLayersWithParent is the one attachment lowering.
// parent is the box the value hangs from; nil means "the first sized image
// layer of layers". A caller whose parent geometry is only final after a later
// pass (the camera-pan strip is fitted as a whole) passes that box explicitly,
// so the safe-area placement always measures the box the render will show.
func appendEditorialAttachmentLayersWithParent(ri resolvedItem, src *semanticPlan, layers []Layer, parentOverride *Layer) ([]Layer, error) {
	attachments := src.editorialAttachments[ri.Item.ID]
	if len(attachments) == 0 {
		return layers, nil
	}
	if !isImageKind(ri.Kind) && !isEntityKind(ri.Kind) && !isGroupKind(ri.Kind) {
		return nil, fmt.Errorf("overlay: editorial attachments on %q require an image or entity item", ri.Item.ID)
	}
	parent := Layer{}
	if parentOverride != nil {
		parent = *parentOverride
	} else {
		index := editorialAttachmentParentIndex(layers)
		if index < 0 {
			return nil, fmt.Errorf("overlay: editorial attachments on %q have no sized parent layer", ri.Item.ID)
		}
		parent = layers[index]
	}
	parentBounds := editorialAttachmentParentBounds(src.Width, src.Height, parent)
	if parentBounds.Width <= 0 || parentBounds.Height <= 0 {
		return nil, fmt.Errorf("overlay: editorial attachment parent %q has invalid final bounds", parent.ID)
	}
	window := editoriallayers.Window{StartUS: 0, DurationUS: 1}
	document := &editoriallayers.Document{SchemaVersion: editoriallayers.SchemaVersion, CompositionID: "runtime:" + ri.Item.ID,
		SceneID: ri.Item.SceneID, Window: window, Layers: []editoriallayers.Layer{{LayerID: "parent", Role: editoriallayers.RoleImage}}}
	attachmentIDs := make([]string, len(attachments))
	for index, attachment := range attachments {
		id := strings.TrimSpace(attachment.AttachmentID)
		if id == "" {
			id = fmt.Sprintf("%s_attachment_%d", ri.Item.ID, index+1)
		}
		attachmentIDs[index] = id
		role := attachment.Role
		if role == "caption" {
			return nil, fmt.Errorf("overlay: caption attachment %q is not yet a supported final text role", id)
		}
		document.Layers = append(document.Layers, editoriallayers.Layer{LayerID: id, Role: role, ParentLayerID: "parent", Position: attachment.Position})
	}
	context := editoriallayers.LayoutContext{
		CanvasWidth: float64(src.Width), CanvasHeight: float64(src.Height),
		SafeInset: float64(min(src.Width, src.Height)) * 0.06, Gap: float64(min(src.Width, src.Height)) * 0.025,
		LayerBounds: map[string]editoriallayers.Rect{"parent": {X: parentBounds.X, Y: parentBounds.Y, Width: parentBounds.Width, Height: parentBounds.Height}},
		LayerSizes:  make(map[string]editoriallayers.Size, len(attachments)),
	}
	for _, layer := range layers {
		if layer.ID == parent.ID || len(layer.Size) < 2 || layer.Size[0] <= 0 || layer.Size[1] <= 0 {
			continue
		}
		var bounds editoriallayers.Rect
		if layer.Type == "image" && len(layer.Position) >= 2 {
			imageRect := EntityCardImageBoundsFromCenter(src.Width, src.Height, layer.Position, layer.Size[0], layer.Size[1])
			bounds = editoriallayers.Rect{X: imageRect.X, Y: imageRect.Y, Width: imageRect.Width, Height: imageRect.Height}
		} else if layer.Type == "text" && len(layer.Position) >= 2 {
			bounds = editoriallayers.Rect{X: layer.Position[0] - layer.Size[0]/2, Y: layer.Position[1] - layer.Size[1]/2, Width: layer.Size[0], Height: layer.Size[1]}
		} else {
			continue
		}
		context.Obstacles = append(context.Obstacles, bounds)
	}
	for index, attachment := range attachments {
		width := float64(src.Width) * 0.28
		fontSize := editorialAttachmentFontSize(src.Width, src.Height)
		text := strings.TrimSpace(attachment.Value)
		if attachment.Role == "metric" {
			text += " " + strings.TrimSpace(attachment.Unit)
		}
		lines := max(1, (len([]rune(text))*int(fontSize*0.58)+int(width)-1)/int(width))
		height := max(int(fontSize*1.55), lines*int(fontSize*1.35))
		context.LayerSizes[attachmentIDs[index]] = editoriallayers.Size{Width: width, Height: float64(height)}
	}
	placementPlan := &editoriallayers.Plan{Document: document}
	placements, err := placementPlan.ResolveAttachmentPlacements(context)
	if err != nil {
		return nil, fmt.Errorf("overlay: item %q attachment safe-area placement: %w", ri.Item.ID, err)
	}
	placementByID := make(map[string]editoriallayers.PhysicalPlacement, len(placements))
	for _, placement := range placements {
		placementByID[placement.LayerID] = placement
	}
	for index, attachment := range attachments {
		id := attachmentIDs[index]
		placement, ok := placementByID[id]
		if !ok {
			return nil, fmt.Errorf("overlay: item %q attachment %q has no physical placement", ri.Item.ID, id)
		}
		text := strings.TrimSpace(attachment.Value)
		role, target, template := textRoleDate, TargetDate, "TIMELINE_DATE_CARD"
		if attachment.Role == "metric" {
			text += " " + strings.TrimSpace(attachment.Unit)
			role, target, template = textRoleMetric, TargetMetric, "METRIC_STAT_CARD"
		}
		bounds := placement.Bounds
		fontSize := editorialAttachmentFontSize(src.Width, src.Height)
		styleParams := map[string]any{
			"font_size_px": fontSize,
			"position_x":   bounds.X + bounds.Width/2, "position_y": bounds.Y + bounds.Height/2,
			"width": bounds.Width, "height": bounds.Height,
		}
		spec := resolvedTextSpec{
			Text: text, BoxWidth: int(bounds.Width), BoxHeight: int(bounds.Height), Size: []float64{bounds.Width, bounds.Height},
			Position:    canvasBoxPosition("text", bounds.X, bounds.Y, bounds.Width, bounds.Height, src.Width, src.Height),
			CanvasWidth: src.Width, CanvasHeight: src.Height,
			Style:    &LayerStyle{Font: OfficialFontPathForLanguage(src.Language)},
			MotionID: attachment.MotionID, MotionParams: map[string]any{"enter_frames": 8},
			StyleParams: styleParams, MotionTarget: target, StylePolicy: role, FontSize: styleParams["font_size_px"].(float64),
			OverrideFill: "#F8F5EA",
		}
		startFrame, endFrame := usFrames(attachment.StartUS, attachment.StartUS+attachment.DurationUS, int64(src.FPSNum), int64(src.FPSDen))
		if attachment.DurationUS <= 0 || endFrame <= startFrame {
			return nil, fmt.Errorf("overlay: item %q attachment %q has no representable frame window", ri.Item.ID, id)
		}
		layer, err := compileResolvedText(ri.Item.ID+":"+id, startFrame, endFrame, spec)
		if err != nil {
			return nil, fmt.Errorf("overlay: item %q %s attachment %q: %w", ri.Item.ID, template, id, err)
		}
		layer.Position = spec.Position
		layers = append(layers, layer)
	}
	return layers, nil
}

// editorialAttachmentParentIndex finds the layer an attachment hangs from: the
// first image layer whose box is already resolved, or — for a text-only entity
// card — the card's own text layer. Image first keeps the historical placement
// unchanged whenever a portrait exists.
func editorialAttachmentParentIndex(layers []Layer) int {
	for index := range layers {
		if layers[index].Type == "image" && editorialLayerBoxResolved(layers[index]) {
			return index
		}
	}
	for index := range layers {
		if layers[index].Type == "text" && editorialLayerBoxResolved(layers[index]) {
			return index
		}
	}
	return -1
}

func editorialLayerBoxResolved(layer Layer) bool {
	return len(layer.Size) >= 2 && layer.Size[0] > 0 && layer.Size[1] > 0
}

// editorialAttachmentParentBounds is the box the attachment is placed around.
// An image is a rendered portrait with the historical entity-card padding; a
// text parent is its own measured text box, so a date sits below/above the
// sentence instead of around an imaginary portrait.
func editorialAttachmentParentBounds(canvasW, canvasH int, parent Layer) editoriallayers.Rect {
	if parent.Type == "text" && len(parent.Size) >= 2 && len(parent.Position) >= 2 {
		return editoriallayers.Rect{
			X: parent.Position[0] - parent.Size[0]/2, Y: parent.Position[1] - parent.Size[1]/2,
			Width: parent.Size[0], Height: parent.Size[1],
		}
	}
	bounds := EntityCardImageBoundsFromCenter(canvasW, canvasH, parent.Position, parent.Size[0], parent.Size[1])
	return editoriallayers.Rect{X: bounds.X, Y: bounds.Y, Width: bounds.Width, Height: bounds.Height}
}

func editorialAttachmentFontSize(width, height int) float64 {
	return min(42, max(18, float64(min(width, height))*0.06))
}
