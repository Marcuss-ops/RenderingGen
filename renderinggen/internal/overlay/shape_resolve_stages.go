package overlay

// shape_resolve_stages.go splits resolveShape into three independent stages:
// canvas geometry, procedural parameters and paint. Each stage validates and
// returns only its own contract, so a geometry bug cannot hide inside a
// 300-line lowering and a paint change cannot move the shape's box.
import (
	"fmt"
	"math"
)

// resolveShapeCanvas resolves the shape's box and top-left position. An
// omitted position centres a sub-canvas shape exactly once, here.
func resolveShapeCanvas(ri resolvedItem, src *semanticPlan) (float64, float64, []float64, error) {
	width := float64(src.Width)
	height := float64(src.Height)
	if raw, exists := ri.Params["width"]; exists {
		w, err := toFloat(raw)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("overlay: item %q requires positive finite width", ri.Item.ID)
		}
		if err := validateDimension(w, "width", ri.Item.ID); err != nil {
			return 0, 0, nil, err
		}
		width = w
	}
	if raw, exists := ri.Params["height"]; exists {
		h, err := toFloat(raw)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("overlay: item %q requires positive finite height", ri.Item.ID)
		}
		if err := validateDimension(h, "height", ri.Item.ID); err != nil {
			return 0, 0, nil, err
		}
		height = h
	}
	if err := validateDimension(width, "width", ri.Item.ID); err != nil {
		return 0, 0, nil, err
	}
	if err := validateDimension(height, "height", ri.Item.ID); err != nil {
		return 0, 0, nil, err
	}

	pos := []float64{0, 0}
	if pRaw, ok := ri.Params["position"]; ok {
		p, err := parse2Floats(pRaw)
		if err != nil {
			return 0, 0, nil, fmt.Errorf("overlay: item %q shape.position must contain two finite numbers: %w", ri.Item.ID, err)
		}
		// parse2Floats is the only producer of p and already rejects a non-finite
		// component, so the stage does not need to test finiteness again.
		pos = p
	} else if width < float64(src.Width) || height < float64(src.Height) {
		pos = []float64{(float64(src.Width) - width) / 2, (float64(src.Height) - height) / 2}
	}

	return width, height, pos, nil
}

// applyShapeProceduralParams lowers the shape-family parameters (points,
// rotations, radii, arcs and device frames) onto the layer shape.
func applyShapeProceduralParams(shape *LayerShape, ri resolvedItem, shapeType string, width, height float64) error {
	if err := applyShapePoints(shape, ri); err != nil {
		return err
	}
	if err := applyShapeOptionalNumbers(shape, ri); err != nil {
		return err
	}
	if err := applyShapeRadius(shape, ri, shapeType, width, height); err != nil {
		return err
	}
	if err := applyShapeCornerRadius(shape, ri, width, height); err != nil {
		return err
	}
	return applyShapeDeviceFrame(shape, ri, shapeType)
}

func applyShapePoints(shape *LayerShape, ri resolvedItem) error {
	ptsRaw, ok := ri.Params["points"]
	if !ok {
		return nil
	}
	pts, err := toInt(ptsRaw)
	if err != nil || pts < 3 || pts > 64 {
		return fmt.Errorf("overlay: item %q shape.points %v must be in [3, 64]", ri.Item.ID, ptsRaw)
	}
	shape.Points = pts
	return nil
}

func applyShapeOptionalNumbers(shape *LayerShape, ri resolvedItem) error {
	numbers := []struct {
		primary string
		dst     *float64
		min     float64
		max     float64
		aliases []string
	}{
		{"rotation_degrees", &shape.RotationDeg, math.Inf(-1), math.Inf(1), []string{"rotation", "shape_rotation_deg"}},
		{"inner_radius_ratio", &shape.InnerRadius, 0.05, 0.95, nil},
		{"grid_spacing", &shape.GridSpacing, 4, 512, []string{"spacing"}},
		{"grid_line_width", &shape.GridLineWidth, 0.25, 32, []string{"line_width"}},
		{"dot_radius", &shape.DotRadius, 0.5, 64, []string{"dotRadius"}},
		{"arc_start_deg", &shape.ArcStartDeg, math.Inf(-1), math.Inf(1), []string{"start_deg"}},
		{"arc_sweep_deg", &shape.ArcSweepDeg, 1, 359.9, []string{"sweep_deg"}},
		{"arc_thickness", &shape.ArcThickness, 0, 10000, []string{"thickness"}},
	}
	for _, number := range numbers {
		value, ok, err := optionalShapeNumber(ri.Params, ri.Item.ID, number.primary, number.min, number.max, append([]string{number.primary}, number.aliases...)...)
		if err != nil {
			return err
		}
		if ok {
			*number.dst = value
		}
	}
	return nil
}

func applyShapeRadius(shape *LayerShape, ri resolvedItem, shapeType string, width, height float64) error {
	maxRad := math.Min(width, height) * 0.5
	rad, ok, err := optionalShapeNumber(ri.Params, ri.Item.ID, "radius", 0, math.Inf(1), "radius")
	if err != nil {
		return err
	}
	if ok {
		if shapeType == "rounded_rect" && rad > maxRad {
			return fmt.Errorf("overlay: item %q rounded_rect radius %v exceeds half the smaller dimension %v", ri.Item.ID, rad, maxRad)
		}
		shape.Radius = rad
	}
	return nil
}

func applyShapeCornerRadius(shape *LayerShape, ri resolvedItem, width, height float64) error {
	crRaw, ok := ri.Params["corner_radius"]
	if !ok {
		return nil
	}
	cr, err := parse4Floats(crRaw)
	if err != nil {
		return fmt.Errorf("overlay: item %q shape.corner_radius must contain [tl, tr, br, bl]: %w", ri.Item.ID, err)
	}
	// parse4Floats is the only source of cr and it rejects a non-finite
	// component before returning, so every entry here is already finite.
	maxRad := math.Min(width, height) * 0.5
	for i, c := range cr {
		if c < 0 || c > maxRad {
			return fmt.Errorf("overlay: item %q corner_radius[%d]=%v outside [0, %v]", ri.Item.ID, i, c, maxRad)
		}
	}
	shape.CornerRadius = cr
	return nil
}

func applyShapeDeviceFrame(shape *LayerShape, ri resolvedItem, shapeType string) error {
	if shapeType != "device_frame" && ri.Params["device_frame_kind"] == nil && ri.Params["device"] == nil {
		return nil
	}
	dfKind := stringParam(ri.Params, "device_frame_kind", "")
	if dfKind == "" {
		dfKind = stringParam(ri.Params, "device", "phone")
	}
	if dfKind != "phone" && dfKind != "browser" && dfKind != "window" {
		return fmt.Errorf("overlay: item %q device_frame_kind must be phone or browser", ri.Item.ID)
	}
	shape.DeviceFrame = dfKind
	shape.Device = dfKind
	chrome := true
	if rawChrome, exists := ri.Params["chrome"]; exists {
		value, ok := rawChrome.(bool)
		if !ok {
			return fmt.Errorf("overlay: item %q device_frame chrome must be a boolean", ri.Item.ID)
		}
		chrome = value
	}
	shape.Chrome = &chrome
	return nil
}

// applyShapePaint lowers fills, gradients, strokes and effects. It runs after
// geometry so family defaults can depend on the resolved type and size.
func applyShapePaint(shape *LayerShape, ri resolvedItem, shapeType string) ([]LayerEffect, error) {
	// 2. Fills and Gradients
	if fill, hasFill := ri.Params["fill"]; hasFill {
		if color, hasColor := ri.Params["color"]; hasColor && color != fill {
			return nil, fmt.Errorf("overlay: item %q fill and color disagree", ri.Item.ID)
		}
	}
	if gradRaw, ok := firstParam(ri.Params, "fill_gradient", "gradient"); ok {
		grad, err := parseGradient(gradRaw, ri.Item.ID)
		if err != nil {
			return nil, err
		}
		shape.Gradient = grad
		shape.Fill = grad
	} else if fillRaw, ok := firstParam(ri.Params, "fill", "color"); ok {
		col, err := parseRGBA(fillRaw)
		if err != nil {
			return nil, fmt.Errorf("overlay: item %q shape.fill is invalid: %w", ri.Item.ID, err)
		}
		shape.Fill = col
	}

	// 3. Stroke
	if strokeValue, exists := ri.Params["stroke"]; exists {
		strokeRaw, ok := strokeValue.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("overlay: item %q shape.stroke must be an object", ri.Item.ID)
		}
		for key := range strokeRaw {
			if key != "color" && key != "width" {
				return nil, fmt.Errorf("overlay: item %q shape.stroke has unsupported property %q", ri.Item.ID, key)
			}
		}
		colStr := "#FFFFFF"
		if cRaw, exists := strokeRaw["color"]; exists {
			value, ok := cRaw.(string)
			if !ok {
				return nil, fmt.Errorf("overlay: item %q shape.stroke.color must be a hex color string", ri.Item.ID)
			}
			if _, err := parseHexColor(value); err != nil {
				return nil, fmt.Errorf("overlay: item %q shape.stroke.color is invalid: %w", ri.Item.ID, err)
			}
			colStr = value
		}
		w := 1.0
		if wRaw, exists := strokeRaw["width"]; exists {
			wf, err := toFloat(wRaw)
			if err != nil || wf < 0 || !finite(wf) {
				return nil, fmt.Errorf("overlay: item %q shape.stroke.width must be a non-negative finite number", ri.Item.ID)
			}
			w = wf
		}
		shape.Stroke = &LayerStroke{Color: colStr, Width: w}
	} else if shapeType == "grid" && shape.GridLineWidth > 0 {
		shape.Stroke = &LayerStroke{Color: "#FFFFFF", Width: shape.GridLineWidth}
	} else if shapeType == "arc" {
		sw := 2.0
		if shape.ArcThickness > 0 {
			sw = shape.ArcThickness
		}
		shape.Stroke = &LayerStroke{Color: "#FFFFFF", Width: sw}
	}

	if shapeType == "device_frame" && shape.Fill == nil {
		shape.Fill = []float64{0.12, 0.16, 0.23, 1.0}
	}
	if shapeType == "arc" {
		shape.Fill = nil
	}

	// 4. Effects
	var effects []LayerEffect
	if effRaw, ok := ri.Params["effects"]; ok {
		effs, err := resolveLayerEffects(effRaw, ri.Item.ID)
		if err != nil {
			return nil, err
		}
		effects = effs
	}

	return effects, nil
}
