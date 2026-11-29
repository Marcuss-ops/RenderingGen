package overlay

import (
	"fmt"
	"math"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

func appendEditorialMapCalloutLayers(plan *Plan, src *semanticPlan, registry *assetRegistry, items []resolvedItem) error {
	if plan == nil || src == nil || len(src.editorialMapCallouts) == 0 {
		return nil
	}
	if len(plan.CameraSamples) == 0 {
		return fmt.Errorf("overlay: editorial map callouts require baked camera samples")
	}
	for _, item := range items {
		callouts := src.editorialMapCallouts[item.Item.ID]
		if len(callouts) == 0 {
			continue
		}
		if item.Kind != KindMap || item.Map == nil || item.Map.Camera == nil {
			return fmt.Errorf("overlay: map callouts on %q require a moving-camera map", item.Item.ID)
		}
		for _, callout := range callouts {
			path := registry.Path(callout.Asset.AssetID)
			if path == "" {
				return fmt.Errorf("overlay: editorial map callout asset %q was not registered", callout.Asset.AssetID)
			}
			pin, ok := mapPinByID(item.Map, callout.PinID)
			if !ok {
				return fmt.Errorf("overlay: editorial map callout pin %q is missing after map resolution", callout.PinID)
			}
			projections := make([]editoriallayers.PinProjection, 0, item.End-item.Start)
			for frame := item.Start; frame < item.End; frame++ {
				if frame < 0 || frame >= int64(len(plan.CameraSamples)) {
					return fmt.Errorf("overlay: editorial map callout frame %d is outside baked camera samples", frame)
				}
				pose := plan.CameraSamples[frame]
				x, y := projectMapPin(pin, *item.Map.Camera, pose.Camera, src.Width, src.Height)
				projections = append(projections, editoriallayers.PinProjection{Frame: float64(frame), X: x, Y: y})
			}
			layerID := fmt.Sprintf("%s:callout:%s", item.Item.ID, callout.PinID)
			declaration := editoriallayers.Layer{LayerID: layerID, Role: editoriallayers.RoleMapCallout, AnchorPinID: callout.PinID, Position: callout.Placement, MotionID: callout.MotionID, StartUS: 0, DurationUS: 1, Asset: &editoriallayers.AssetRef{AssetID: callout.Asset.AssetID, SHA256: callout.Asset.SHA256, MediaType: "image/jpeg"}}
			layoutPlan := &editoriallayers.Plan{
				Document: &editoriallayers.Document{SchemaVersion: editoriallayers.SchemaVersion, CompositionID: "runtime:" + item.Item.ID, SceneID: item.Item.SceneID, Window: editoriallayers.Window{DurationUS: 1}, Layers: []editoriallayers.Layer{{LayerID: item.Item.ID, Role: editoriallayers.RoleMap}, declaration}},
				Callouts: map[string]string{callout.PinID: layerID},
			}
			context := editoriallayers.LayoutContext{CanvasWidth: float64(src.Width), CanvasHeight: float64(src.Height), SafeInset: float64(min(src.Width, src.Height)) * .06, Gap: float64(min(src.Width, src.Height)) * .025}
			for _, obstacle := range plan.Layers {
				if obstacle.Type != "text" || len(obstacle.Position) < 2 || len(obstacle.Size) < 2 || obstacle.ID == "" {
					continue
				}
				context.Obstacles = append(context.Obstacles, editoriallayers.Rect{X: obstacle.Position[0] - obstacle.Size[0]/2, Y: obstacle.Position[1] - obstacle.Size[1]/2, Width: obstacle.Size[0], Height: obstacle.Size[1]})
			}
			placement, err := layoutPlan.ResolveMapCalloutGeometry(layerID, callout.PinID, callout.Placement, editoriallayers.Size{Width: callout.Width, Height: callout.Height}, projections, context)
			if err != nil {
				return fmt.Errorf("overlay: map %q callout %q: %w", item.Item.ID, callout.PinID, err)
			}
			bounds := placement.Bounds
			start, duration := item.Start, item.End-item.Start
			plan.Layers = append(plan.Layers, Layer{ID: layerID, Type: "image", Asset: path, Size: []float64{bounds.Width, bounds.Height}, Fit: FitCover,
				Position: []float64{bounds.X + bounds.Width/2 - float64(src.Width)/2, bounds.Y + bounds.Height/2 - float64(src.Height)/2}, StartFrame: start, DurationFrames: duration, ScreenSpace: true, Enable3D: false})
			tracks, err := mapCalloutLeaderTracks(placement.LeaderSamples, start, 100, src.Width, src.Height)
			if err != nil {
				return fmt.Errorf("overlay: map %q callout %q leader: %w", item.Item.ID, callout.PinID, err)
			}
			plan.Layers = append(plan.Layers, Layer{ID: layerID + ":leader", Type: "shape", Shape: &LayerShape{Type: "rect", Fill: []float64{0.973, 0.965, 0.945, 1}}, Size: []float64{100, 3},
				Position: []float64{tracks[0].Keyframes[0].Value.(float64) + float64(src.Width)/2 - 50, tracks[1].Keyframes[0].Value.(float64) + float64(src.Height)/2 - 1.5}, Animation: &LayerAnimation{Tracks: tracks},
				StartFrame: start, DurationFrames: duration, ScreenSpace: true, Enable3D: false})
		}
	}
	return nil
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
