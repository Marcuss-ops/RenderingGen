package overlay

import (
	"fmt"
	"math"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

// The photo card's published box. A producer may author another box; these are
// the bounds the compiler admits and the size used when it authors none.
const (
	editorialMapCalloutDefaultWidth  = 220.0
	editorialMapCalloutDefaultHeight = 140.0
	editorialMapCalloutMinWidth      = 64.0
	editorialMapCalloutMinHeight     = 48.0
)

func appendEditorialMapCalloutLayers(plan *Plan, src *semanticPlan, registry *assetRegistry, items []resolvedItem) error {
	if plan == nil || src == nil || len(src.editorialMapCallouts) == 0 {
		return nil
	}
	for _, item := range items {
		callouts := src.editorialMapCallouts[item.Item.ID]
		if len(callouts) == 0 {
			continue
		}
		if item.Kind != KindMap || item.Map == nil {
			return fmt.Errorf("overlay: map callouts on %q require a map item", item.Item.ID)
		}
		for _, callout := range callouts {
			if err := appendEditorialMapCallout(plan, src, registry, item, callout); err != nil {
				return err
			}
		}
	}
	return nil
}

func appendEditorialMapCallout(plan *Plan, src *semanticPlan, registry *assetRegistry, item resolvedItem, callout editorialMapCallout) error {
	path := registry.Path(callout.Asset.AssetID)
	if path == "" {
		return fmt.Errorf("overlay: editorial map callout asset %q was not registered", callout.Asset.AssetID)
	}
	start, duration, err := mapCalloutFrameWindow(item, callout, src)
	if err != nil {
		return err
	}
	projections, err := mapCalloutPinProjections(item, callout, plan, src, start, duration)
	if err != nil {
		return err
	}
	if err := pinScreenSpaceCalloutPin(plan, item, callout, src, projections); err != nil {
		return err
	}
	layerID := fmt.Sprintf("%s:callout:%s", item.Item.ID, callout.PinID)
	declaration := editoriallayers.Layer{LayerID: layerID, Role: editoriallayers.RoleMapCallout, AnchorPinID: callout.PinID, Position: callout.Placement, MotionID: callout.MotionID, StartUS: 0, DurationUS: 1, Asset: &editoriallayers.AssetRef{AssetID: callout.Asset.AssetID, SHA256: callout.Asset.SHA256, MediaType: "image/jpeg"}}
	layoutPlan := &editoriallayers.Plan{
		Document: &editoriallayers.Document{SchemaVersion: editoriallayers.SchemaVersion, CompositionID: "runtime:" + item.Item.ID, SceneID: item.Item.SceneID, Window: editoriallayers.Window{DurationUS: 1}, Layers: []editoriallayers.Layer{{LayerID: item.Item.ID, Role: editoriallayers.RoleMap}, declaration}},
		Callouts: map[string]string{callout.PinID: layerID},
	}
	context := editoriallayers.LayoutContext{CanvasWidth: float64(src.Width), CanvasHeight: float64(src.Height), SafeInset: float64(min(src.Width, src.Height)) * .06, Gap: float64(min(src.Width, src.Height)) * .025, Obstacles: mapCalloutTextObstacles(plan)}
	placement, err := layoutPlan.ResolveMapCalloutGeometry(layerID, callout.PinID, callout.Placement, editoriallayers.Size{Width: callout.Width, Height: callout.Height}, projections, context)
	if err != nil {
		return fmt.Errorf("overlay: map %q callout %q: %w", item.Item.ID, callout.PinID, err)
	}
	bounds := placement.Bounds
	card := Layer{ID: layerID, Type: "image", Asset: path, Size: []float64{bounds.Width, bounds.Height}, Fit: FitCover,
		Position: []float64{bounds.X + bounds.Width/2 - float64(src.Width)/2, bounds.Y + bounds.Height/2 - float64(src.Height)/2}, StartFrame: start, DurationFrames: duration, ScreenSpace: true, Enable3D: false}
	if err := applyMapCalloutChoreography(&card, callout, duration); err != nil {
		return err
	}
	plan.Layers = append(plan.Layers, card)
	tracks, err := mapCalloutLeaderTracks(placement.LeaderSamples, start, 100, src.Width, src.Height)
	if err != nil {
		return fmt.Errorf("overlay: map %q callout %q leader: %w", item.Item.ID, callout.PinID, err)
	}
	plan.Layers = append(plan.Layers, Layer{ID: layerID + ":leader", Type: "shape", Shape: &LayerShape{Type: "rect", Fill: []float64{0.973, 0.965, 0.945, 1}}, Size: []float64{100, 3},
		Position: []float64{tracks[0].Keyframes[0].Value.(float64) + float64(src.Width)/2 - 50, tracks[1].Keyframes[0].Value.(float64) + float64(src.Height)/2 - 1.5}, Animation: &LayerAnimation{Tracks: tracks},
		StartFrame: start, DurationFrames: duration, ScreenSpace: true, Enable3D: false})
	return nil
}

func mapCalloutTextObstacles(plan *Plan) []editoriallayers.Rect {
	var obstacles []editoriallayers.Rect
	for _, obstacle := range plan.Layers {
		if obstacle.Type != "text" || len(obstacle.Position) < 2 || len(obstacle.Size) < 2 || obstacle.ID == "" {
			continue
		}
		obstacles = append(obstacles, editoriallayers.Rect{X: obstacle.Position[0] - obstacle.Size[0]/2, Y: obstacle.Position[1] - obstacle.Size[1]/2, Width: obstacle.Size[0], Height: obstacle.Size[1]})
	}
	return obstacles
}

// mapCalloutFrameWindow resolves the callout's own window onto plan frames.
// An unauthored window inherits the map item window; an authored one was
// already admitted inside it, so the only failure left here is a window
// shorter than one frame.
func mapCalloutFrameWindow(item resolvedItem, callout editorialMapCallout, src *semanticPlan) (int64, int64, error) {
	if callout.DurationUS <= 0 {
		return item.Start, item.End - item.Start, nil
	}
	startFrame, endFrame := usFrames(callout.StartUS, callout.StartUS+callout.DurationUS, int64(src.FPSNum), int64(src.FPSDen))
	if endFrame <= startFrame {
		return 0, 0, fmt.Errorf("overlay: map callout %q window is shorter than one frame", callout.PinID)
	}
	return startFrame, endFrame - startFrame, nil
}

// pinScreenSpaceCalloutPin moves the camera-moved pin marker and its label onto
// the screen-space path used by the card and leader. Chronon does not draw
// 2.5D-projected shapes or text surfaces on this path, so a pin left as an
// enable_3d ellipse is simply absent from decoded frames while the basemap
// image renders. One sampled position track per frame keeps the marker on the
// same projection the leader ends at.
func pinScreenSpaceCalloutPin(plan *Plan, item resolvedItem, callout editorialMapCallout, src *semanticPlan, projections []editoriallayers.PinProjection) error {
	if item.Map == nil || item.Map.Camera == nil || len(projections) == 0 {
		return nil
	}
	resolvedPin, ok := mapResolvedPinByID(item.Map, callout.PinID)
	if !ok {
		return fmt.Errorf("overlay: map callout pin %q is missing after map resolution", callout.PinID)
	}
	markerID := mapPinLayerID(item.Item.ID, callout.PinID)
	labelID := mapPinLabelLayerID(item.Item.ID, callout.PinID)
	fullProjections, err := mapCalloutPinProjections(item, callout, plan, src, item.Start, item.End-item.Start)
	if err != nil {
		return err
	}
	labelDX := resolvedPin.LabelTopLeft[0] + resolvedPin.LabelWidth/2 - resolvedPin.RasterX
	labelDY := resolvedPin.LabelTopLeft[1] + resolvedPin.LabelHeight/2 - resolvedPin.RasterY
	for index := range plan.Layers {
		pinCalloutLayerScreenSpace(&plan.Layers[index], markerID, labelID, fullProjections, labelDX, labelDY)
	}
	return nil
}

func pinCalloutLayerScreenSpace(layer *Layer, markerID, labelID string, projections []editoriallayers.PinProjection, labelDX, labelDY float64) {
	var positionX, positionY float64
	switch layer.ID {
	case markerID:
		// Screen-space shapes are placed by the absolute top-left of their
		// box; the marker's sampled projection is its centre.
		positionX = projections[0].X - layer.Size[0]/2
		positionY = projections[0].Y - layer.Size[1]/2
	case labelID:
		// Screen-space text uses the absolute centre of its box.
		positionX = projections[0].X + labelDX
		positionY = projections[0].Y + labelDY
	default:
		return
	}
	tracks := mapPinScreenTracks(projections, layer.StartFrame)
	layer.ScreenSpace = true
	layer.Enable3D = false
	if layer.Animation == nil {
		layer.Animation = &LayerAnimation{}
	}
	kept := layer.Animation.Tracks[:0]
	for _, track := range layer.Animation.Tracks {
		if track.Property != "position_x" && track.Property != "position_y" {
			kept = append(kept, track)
		}
	}
	layer.Animation.Tracks = append(kept, tracks...)
	layer.Position = []float64{positionX, positionY}
}

// mapPinScreenTracks bakes one position delta per sampled camera frame. The
// screen-space renderer applies these tracks relative to the layer's static
// position, which is why the caller stores the frame-zero absolute box there
// and every key here is a delta from that first sample.
func mapPinScreenTracks(projections []editoriallayers.PinProjection, startFrame int64) []AnimationTrack {
	xKeys := make([]AnimationKeyframe, len(projections))
	yKeys := make([]AnimationKeyframe, len(projections))
	originX, originY := projections[0].X, projections[0].Y
	for index, projection := range projections {
		frame := int64(math.Round(projection.Frame)) - startFrame
		xKeys[index] = AnimationKeyframe{Frame: frame, Value: projection.X - originX}
		yKeys[index] = AnimationKeyframe{Frame: frame, Value: projection.Y - originY}
	}
	return []AnimationTrack{
		{Property: "position_x", Easing: "linear", Keyframes: xKeys},
		{Property: "position_y", Easing: "linear", Keyframes: yKeys},
	}
}

// mapCalloutPinProjections is one screen-space anchor per callout frame. A
// moving map follows the baked camera pose; a static plate anchors where the
// pin layer draws its marker, so the leader always ends on the visible pin.
func mapCalloutPinProjections(item resolvedItem, callout editorialMapCallout, plan *Plan, src *semanticPlan, start, duration int64) ([]editoriallayers.PinProjection, error) {
	projections := make([]editoriallayers.PinProjection, 0, duration)
	if item.Map.Camera == nil {
		resolvedPin, ok := mapResolvedPinByID(item.Map, callout.PinID)
		if !ok {
			return nil, fmt.Errorf("overlay: editorial map callout pin %q is missing after map resolution", callout.PinID)
		}
		for frame := start; frame < start+duration; frame++ {
			projections = append(projections, editoriallayers.PinProjection{Frame: float64(frame), X: resolvedPin.RasterX, Y: resolvedPin.RasterY})
		}
		return projections, nil
	}
	if len(plan.CameraSamples) == 0 {
		return nil, fmt.Errorf("overlay: editorial map callouts require baked camera samples")
	}
	pin, ok := mapPinByID(item.Map, callout.PinID)
	if !ok {
		return nil, fmt.Errorf("overlay: editorial map callout pin %q is missing after map resolution", callout.PinID)
	}
	for frame := start; frame < start+duration; frame++ {
		if frame < 0 || frame >= int64(len(plan.CameraSamples)) {
			return nil, fmt.Errorf("overlay: editorial map callout frame %d is outside baked camera samples", frame)
		}
		pose := plan.CameraSamples[frame]
		x, y := projectMapPin(pin, *item.Map.Camera, pose.Camera, src.Width, src.Height)
		projections = append(projections, editoriallayers.PinProjection{Frame: float64(frame), X: x, Y: y})
	}
	return projections, nil
}

// applyMapCalloutChoreography applies the admitted choreography to the card.
// Screen-space cards cannot carry a camera-backed recipe: the 3D routing bit
// would make the engine reject a plan that has no world camera for the card.
func applyMapCalloutChoreography(card *Layer, callout editorialMapCallout, duration int64) error {
	id := strings.TrimSpace(callout.MotionID)
	if id == "" {
		return nil
	}
	resolved, err := resolveRegisteredMotion(id)
	if err != nil {
		return fmt.Errorf("overlay: map callout %q choreography %q: %w", callout.PinID, id, err)
	}
	if resolved == nil {
		return fmt.Errorf("overlay: map callout %q choreography %q is not a registered motion", callout.PinID, id)
	}
	animation, err := imageMotionAnimationResolved(id, nil, duration, 0, card.ID, TargetImage, resolved)
	if err != nil {
		return err
	}
	if layerUses3D(animation) {
		return fmt.Errorf("overlay: map callout %q choreography %q is camera-backed and cannot drive a screen-space card", callout.PinID, id)
	}
	applyMotionRouting(card, animation)
	return nil
}

func mapResolvedPinByID(resolved *resolvedMap, id string) (resolvedMapPin, bool) {
	for _, pin := range resolved.Pins {
		if pin.Contract.ID == id {
			return pin, true
		}
	}
	return resolvedMapPin{}, false
}

func mapPinByID(resolved *resolvedMap, id string) (SemanticMapPin, bool) {
	for _, pin := range resolved.Pins {
		if pin.Contract.ID == id {
			return pin.Contract, true
		}
	}
	return SemanticMapPin{}, false
}

func projectMapPin(pin SemanticMapPin, move SemanticMapCameraMove, camera CameraPlan, width, height int) (float64, float64) {
	worldX, worldY := mapWorldPoint(pin.Latitude, pin.Longitude, int(move.StartZoom), move.From)
	x, y := worldX-camera.Position[0], worldY-camera.Position[1]
	// Apply the map camera's authored bearing and tilt to the geographic point
	// before the orthographic zoom. Map callout tracks use the same baked pose
	// sequence as the renderer, one screen-space endpoint for each frame.
	bearing := camera.Rotation[2] * math.Pi / 180
	tilt := camera.Rotation[0] * math.Pi / 180
	rx := x*math.Cos(bearing) - y*math.Sin(bearing)
	ry := x*math.Sin(bearing) + y*math.Cos(bearing)
	ry *= math.Cos(tilt)
	return float64(width)/2 + rx*camera.Zoom, float64(height)/2 - ry*camera.Zoom
}

func mapCalloutLeaderTracks(samples []editoriallayers.LeaderSample, startFrame int64, baseLen float64, canvasWidth, canvasHeight int) ([]AnimationTrack, error) {
	if len(samples) == 0 || baseLen <= 0 {
		return nil, fmt.Errorf("leader requires samples and a positive base length")
	}
	properties := []string{"position_x", "position_y", "scale_x", "rotation_z"}
	keys := make([][]AnimationKeyframe, len(properties))
	previousAngle := 0.0
	for index, sample := range samples {
		dx, dy := sample.ToX-sample.FromX, sample.ToY-sample.FromY
		angle := math.Atan2(dy, dx) * 180 / math.Pi
		if index > 0 {
			for angle-previousAngle > 180 {
				angle -= 360
			}
			for angle-previousAngle < -180 {
				angle += 360
			}
		}
		previousAngle = angle
		frame := int64(sample.Frame) - startFrame
		values := []float64{(sample.FromX+sample.ToX)/2 - float64(canvasWidth)/2, (sample.FromY+sample.ToY)/2 - float64(canvasHeight)/2, math.Hypot(dx, dy) / baseLen, angle}
		for axis, value := range values {
			keys[axis] = append(keys[axis], AnimationKeyframe{Frame: frame, Value: value})
		}
	}
	tracks := make([]AnimationTrack, len(properties))
	for index, property := range properties {
		tracks[index] = AnimationTrack{Property: property, Easing: "linear", Keyframes: keys[index]}
	}
	return tracks, nil
}
