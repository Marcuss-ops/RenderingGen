package overlay

import (
	"fmt"
	"math"
	"strings"
)

// editorialImageLook maps the two selectable archival treatments to existing
// renderer effects. These are image-only stacks, not full-frame effects.
func editorialImageLook(name string) ([]LayerEffect, bool) {
	stack := map[string][]LayerEffect{
		"archive_print": {
			{Type: "catalog", Params: map[string]any{"effect_id": "color.saturation", "params": []map[string]any{{"param": "value", "value": 0.0}}}},
			{Type: "noise", Params: map[string]any{"amount": 0.055, "size": 1.4, "seed": 1942, "animated": false, "color_mode": "monochrome"}},
			{Type: "vignette", Params: map[string]any{"amount": 0.13, "radius": 0.82, "softness": 0.55}},
		},
		"vintage_film_projection": {
			{Type: "catalog", Params: map[string]any{"effect_id": "color.saturation", "params": []map[string]any{{"param": "value", "value": 0.72}}}},
			{Type: "noise", Params: map[string]any{"amount": 0.045, "size": 1.2, "seed": 1924, "animated": true, "color_mode": "monochrome"}},
			{Type: "vignette", Params: map[string]any{"amount": 0.2, "radius": 0.78, "softness": 0.62}},
			{Type: "chromatic_aberration", Params: map[string]any{"red_offset": 0.8, "blue_offset": -0.8}},
		},
	}
	result, ok := stack[name]
	return result, ok
}

// blackAndWhiteEffect lowers the public black_and_white type to Chronon's
// native color.saturation catalog effect. Both surfaces (clip adjustment stack
// and image/shape layer stack) call this one helper, so a clip request and an
// image look cannot disagree on what "black and white" means. amount 1.0 is
// full desaturation, 0.0 leaves the frame untouched.
func blackAndWhiteEffect(amount float64) LayerEffect {
	return LayerEffect{Type: "catalog", Params: map[string]any{
		"effect_id": "color.saturation",
		"params":    []map[string]any{{"param": "value", "value": 1 - amount}},
	}}
}

// scanlineReferenceHeightPx is the frame height the public scanlines wavelength
// is authored against. The public field is normalized (bounds 0.002..1), while
// Chronon's native scanline pitch is in pixels; both lowering surfaces use this
// one reference so a clip preset and an image effect cannot disagree on the
// look. A 1080p plan therefore gets the authored pitch verbatim.
const scanlineReferenceHeightPx = 1080.0

// scanlinesEffect lowers the public scanlines pseudo-type to Chronon's native
// scanline modulation (a per-axis triangle wave over RGB). The old wave-warp
// lowering passed a normalized amount as an amplitude in pixels, which moved
// the image by a fraction of a pixel and survived as a no-op.
func scanlinesEffect(params map[string]any) LayerEffect {
	amount, _ := toFloat(params["amount"])
	wavelength, _ := toFloat(params["wavelength"])
	pitch := math.Round(wavelength * scanlineReferenceHeightPx)
	pitch = math.Max(1, math.Min(64, pitch))
	return LayerEffect{Type: "scanlines", Params: map[string]any{
		"axis":       "horizontal",
		"spacing_px": pitch,
		"amount":     amount,
		"phase":      0.0,
	}}
}

// resolveClipEffects lowers the clip-level adjustment stack. Parameter names,
// bounds, required fields and surface availability all come from the shared
// effect catalog; this function only decides how a public type becomes
// Chronon primitives (glitch fans out into three effects, scanlines become the
// renderer's native scanline modulation, and so on).
func resolveClipEffects(raw []semanticClipEffect) ([]LayerEffect, error) {
	out := make([]LayerEffect, 0, len(raw))
	for i, spec := range raw {
		typ := spec.Type
		if typ == "" {
			return nil, fmt.Errorf("overlay: clip effect %d requires a type", i)
		}
		definition, ok := effectDefinitionFor(typ, effectSurfaceClip)
		if !ok {
			return nil, fmt.Errorf("overlay: unsupported clip effect type %q", typ)
		}
		params := clipEffectParams(spec)
		for key := range params {
			if _, accepted := definition.params[key]; !accepted {
				return nil, fmt.Errorf("overlay: clip effect %s does not accept %s", typ, key)
			}
		}
		for _, key := range definition.clipRequired {
			if _, present := params[key]; !present {
				return nil, fmt.Errorf("overlay: clip effect %s requires %s", typ, key)
			}
		}
		if err := validateEffectParams(definition, typ, params, "clip effect"); err != nil {
			return nil, err
		}
		effects, ok := lowerClipEffectComplex(typ, params)
		if !ok {
			effects, ok = lowerClipEffectPreset(typ, params)
		}
		if !ok {
			effects = lowerClipEffectPassThrough(typ, params)
		}
		out = append(out, effects...)
	}
	return out, nil
}

func lowerClipEffectComplex(typ string, params map[string]any) ([]LayerEffect, bool) {
	switch typ {
	case "glitch":
		amount := params["amount"].(float64)
		seed := 0
		if value, present := params["seed"].(int); present {
			seed = value
		}
		return []LayerEffect{
			{Type: "wave_warp", Params: map[string]any{"amplitude": 0.025 * amount, "wavelength": 0.035, "speed": 0.0, "direction": []float64{0, 1}, "wave_type": "square"}},
			{Type: "chromatic_aberration", Params: map[string]any{"red_offset": 8 * amount, "blue_offset": -8 * amount}},
			{Type: "noise", Params: map[string]any{"amount": 0.12 * amount, "seed": seed, "animated": true, "color_mode": "rgb", "size": 1.0}},
		}, true
	case "scanlines":
		return []LayerEffect{scanlinesEffect(params)}, true
	case "chromatic_aberration":
		amount := params["amount"].(float64)
		return []LayerEffect{{Type: typ, Params: map[string]any{"red_offset": amount, "blue_offset": -amount}}}, true
	case "banded_grain":
		speed := 0.0
		if value, present := params["speed"].(float64); present {
			speed = value
		}
		seed := 0
		if value, present := params["seed"].(int); present {
			seed = value
		}
		intensity, _ := params["intensity"].(float64)
		// Chronon has no banded_grain decoder. Lower this visual preset to
		// its native monochrome Noise effect so the request is renderable.
		return []LayerEffect{{Type: "noise", Params: map[string]any{
			"amount": math.Min(1, intensity/4), "size": 1.0, "seed": seed,
			"animated": speed > 0, "color_mode": "monochrome",
		}}}, true
	default:
		return nil, false
	}
}

func lowerClipEffectPreset(typ string, params map[string]any) ([]LayerEffect, bool) {
	switch typ {
	case "bloom":
		threshold := 0.8
		if value, present := params["threshold"].(float64); present {
			threshold = value
		}
		return []LayerEffect{{Type: typ, Params: map[string]any{"radius": params["radius"], "intensity": params["intensity"], "threshold": threshold}}}, true
	case "lens_distortion":
		scale := 1.0
		if value, present := params["scale"].(float64); present {
			scale = value
		}
		return []LayerEffect{{Type: typ, Params: map[string]any{"curvature": params["curvature"], "scale": scale}}}, true
	case "glow":
		return []LayerEffect{{Type: typ, Params: map[string]any{"radius": params["radius"], "intensity": params["intensity"]}}}, true
	case "black_and_white":
		return []LayerEffect{blackAndWhiteEffect(params["amount"].(float64))}, true
	case "retro_tv":
		return retroTvStack(params), true
	case "film_halation":
		return []LayerEffect{{Type: "halation", Params: filmHalationParams(params)}}, true
	case "anamorphic_streak":
		return anamorphicStreakStack(params), true
	default:
		return nil, false
	}
}

func lowerClipEffectPassThrough(typ string, params map[string]any) []LayerEffect {
	switch typ {
	case "radial_blur":
		mapped := map[string]any{"amount": params["amount"]}
		copyParam(mapped, "render_samples", params, "size")
		return []LayerEffect{{Type: typ, Params: mapped}}
	case "bulge":
		return []LayerEffect{{Type: typ, Params: params}}
	case "echo":
		mapped := map[string]any{"decay": params["amount"]}
		copyParam(mapped, "echoes", params, "size")
		return []LayerEffect{{Type: typ, Params: mapped}}
	case "twirl":
		mapped := map[string]any{"angle_degrees": params["angle"]}
		copyParam(mapped, "radius", params, "radius")
		return []LayerEffect{{Type: typ, Params: mapped}}
	case "ripple":
		mapped := map[string]any{"radius": params["radius"]}
		copyParam(mapped, "wave_height", params, "amount")
		copyParam(mapped, "wave_speed", params, "speed")
		return []LayerEffect{{Type: typ, Params: mapped}}
	case "sharpen":
		return []LayerEffect{{Type: typ, Params: map[string]any{"amount": params["amount"]}}}
	default:
		return []LayerEffect{{Type: typ, Params: params}}
	}
}

// copyParam moves one optional wire parameter to the renderer's native name.
// An omitted wire field stays omitted, so the renderer's documented default
// applies instead of an explicit zero.
func copyParam(dst map[string]any, nativeKey string, src map[string]any, wireKey string) {
	if value, present := src[wireKey]; present {
		dst[nativeKey] = value
	}
}

// retroTvStack lowers the analog-video look to native primitives. Chronon
// ships no Vulkan kernel for stylize.retro_tv: the scene materializer drops
// the kind, so authoring it as one effect was a silent no-op on the strict GPU
// lane. The look fans out into the three native degradations it stands for —
// chroma fringe, luma interference and scanline modulation — the same way
// glitch and banded_grain lower to primitives the renderer actually executes.
func retroTvStack(params map[string]any) []LayerEffect {
	bleed := effectFloat(params, "amount", 0)
	lumaNoise := effectFloat(params, "intensity", 0)
	smearPx := effectFloat(params, "radius", 0)
	speed := effectFloat(params, "speed", 0)
	seed := effectSeedValue(params)
	out := make([]LayerEffect, 0, 3)
	if smearPx > 0 && bleed > 0 {
		offset := math.Min(32, smearPx) * bleed
		out = append(out, LayerEffect{Type: "chromatic_aberration", Params: map[string]any{
			"red_offset": offset, "blue_offset": -offset}})
	}
	if lumaNoise > 0 {
		out = append(out, LayerEffect{Type: "noise", Params: map[string]any{
			"amount": math.Min(1, lumaNoise), "size": 1.0, "seed": seed,
			"animated": speed > 0, "color_mode": "monochrome"}})
	}
	out = append(out, LayerEffect{Type: "scanlines", Params: map[string]any{
		"axis": "horizontal", "spacing_px": 2.0,
		"amount": math.Min(0.35, bleed*0.5), "phase": 0.0}})
	return out
}

// anamorphicStreakStack lowers the horizontal highlight striature to Chronon's
// native lens flare with only its streak wing enabled (halo and ghost off).
// light.anamorphic_streak has no Vulkan kernel and fails the strict native
// policy; the lens flare streak is the native primitive that draws the same
// horizontal smear. LensFlareParams.radius is a fraction of the frame's
// min(width, height), so the authored pixel length is expressed against the
// same 1080p reference the scanline lowering uses.
func anamorphicStreakStack(params map[string]any) []LayerEffect {
	threshold := effectFloat(params, "threshold", 0.85)
	intensity := effectFloat(params, "intensity", 0.35)
	lengthPx := effectFloat(params, "radius", 128)
	radius := math.Max(0.001, math.Min(1, lengthPx/scanlineReferenceHeightPx))
	return []LayerEffect{{Type: "catalog", Params: map[string]any{
		"effect_id": "light.lens_flare",
		"params": []map[string]any{
			{"param": "threshold", "value": threshold},
			{"param": "intensity", "value": intensity},
			{"param": "radius", "value": radius},
			{"param": "halo", "value": 0.0},
			{"param": "ghost", "value": 0.0},
			{"param": "streak", "value": 1.0},
		},
	}}}
}

func filmHalationParams(params map[string]any) map[string]any {
	mapped := map[string]any{}
	copyParam(mapped, "intensity", params, "intensity")
	copyParam(mapped, "threshold", params, "threshold")
	copyParam(mapped, "softness", params, "softness")
	copyParam(mapped, "radius_px", params, "radius")
	return mapped
}

// clipEffectParams projects the clip wire's flat typed fields onto the shared
// effect parameter vocabulary. Seeds are carried as int so the catalog's
// uint32 validation applies to both surfaces through toInt.
func clipEffectParams(spec semanticClipEffect) map[string]any {
	params := map[string]any{}
	if spec.Amount != nil {
		params["amount"] = *spec.Amount
	}
	if spec.Radius != nil {
		params["radius"] = *spec.Radius
	}
	if spec.Softness != nil {
		params["softness"] = *spec.Softness
	}
	if spec.BlockSize != nil {
		params["block_size"] = *spec.BlockSize
	}
	if spec.Size != nil {
		params["size"] = *spec.Size
	}
	if spec.Angle != nil {
		params["angle"] = *spec.Angle
	}
	if spec.Wavelength != nil {
		params["wavelength"] = *spec.Wavelength
	}
	if spec.Seed != nil {
		params["seed"] = int(*spec.Seed)
	}
	if spec.Animated != nil {
		params["animated"] = *spec.Animated
	}
	if spec.Intensity != nil {
		params["intensity"] = *spec.Intensity
	}
	if spec.Curvature != nil {
		params["curvature"] = *spec.Curvature
	}
	if spec.Scale != nil {
		params["scale"] = *spec.Scale
	}
	if spec.Threshold != nil {
		params["threshold"] = *spec.Threshold
	}
	if spec.Speed != nil {
		params["speed"] = *spec.Speed
	}
	return params
}

// compileClipGrid lowers the clip_grid block through the same shape resolver
// every shape item uses. The block is just a full-frame, screen-space grid;
// keeping a second bounds/fill/stroke implementation here let the two contracts
// drift (spacing, line width and dot radius each had duplicated limits).
func compileClipGrid(grid *semanticClipGrid, width, height int, duration int64, foregroundScale int) (Layer, error) {
	if grid == nil {
		return Layer{}, fmt.Errorf("overlay: clip_grid is required")
	}
	if grid.Scope != "" && grid.Scope != "full_canvas" && grid.Scope != "foreground" {
		return Layer{}, fmt.Errorf("overlay: clip_grid scope must be full_canvas or foreground")
	}
	canvasWidth, canvasHeight := width, height
	if grid.Scope == "foreground" && foregroundScale > 0 && foregroundScale < 100 {
		width = width * foregroundScale / 100
		height = height * foregroundScale / 100
	}
	isDots := grid.Style == "dots" || grid.Style == "dot_grid"
	shapeType := "grid"
	// The generated grid path is centred on the layer's local origin (lines
	// run -width/2..width/2), while `position` names the top-left of the layer
	// box in canvas coordinates. The box therefore has to be centred on the
	// canvas: anchoring a full-frame grid at -width/2 shifted it half a canvas
	// left/up and only the left/top half of the grid was visible.
	params := map[string]any{
		"shape":        shapeType,
		"width":        float64(width),
		"height":       float64(height),
		"grid_spacing": grid.SpacingPX,
		"position":     []float64{float64(canvasWidth-width) / 2, float64(canvasHeight-height) / 2},
		"opacity":      grid.Opacity,
	}
	if isDots {
		shapeType = "dot_grid"
		params["shape"] = shapeType
		params["fill"] = grid.Color
		dotRadius := 2.0
		if grid.DotRadiusPX != nil && *grid.DotRadiusPX > 0 {
			dotRadius = *grid.DotRadiusPX
		}
		// A dot wider than half a cell merges with its neighbours into one
		// smudge, so the declared grid stops being a grid.
		if dotRadius > grid.SpacingPX/2 {
			return Layer{}, fmt.Errorf("overlay: clip_grid dot_radius_px must not exceed half of spacing_px")
		}
		// The procedural dot grid rasterises one circle per cell. A spacing that
		// packs more than the renderer's generated-grid bound has to fail here
		// instead of asking the rasteriser for six figures of circles.
		columns := int(math.Max(1, math.Round(float64(width)/grid.SpacingPX)))
		rows := int(math.Max(1, math.Round(float64(height)/grid.SpacingPX)))
		if int64(columns)*int64(rows) > maxBackdropGridDots {
			return Layer{}, fmt.Errorf("overlay: clip_grid exceeds %d dots; increase spacing_px", maxBackdropGridDots)
		}
		params["dot_radius"] = dotRadius
	} else {
		if grid.LineWidthPX == nil {
			return Layer{}, fmt.Errorf("overlay: clip_grid line_width_px must be in [0.25,32]")
		}
		lineWidth := *grid.LineWidthPX
		params["grid_line_width"] = lineWidth
		params["stroke"] = map[string]any{"color": grid.Color, "width": lineWidth}
	}
	ri := resolvedItem{
		Item:   semanticItem{ID: "clip__grid", Kind: string(KindShape)},
		Params: params,
		Start:  0,
		End:    duration,
	}
	layer, err := resolveShape(ri, &semanticPlan{Width: canvasWidth, Height: canvasHeight})
	if err != nil {
		return Layer{}, err
	}
	layer.ScreenSpace = true
	return layer, nil
}

// resolveLayerEffects lowers an item's ordered effect stack. The shared catalog
// owns availability, parameters and bounds; this function only merges the
// entry-level shorthand (`radius`, `amount`, …) into `params`, applies the
// legacy intensity aliases and keeps authored order.
func resolveLayerEffects(raw any, itemID string) ([]LayerEffect, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("overlay: item %q effects must be an array", itemID)
	}
	if len(list) > 64 {
		return nil, fmt.Errorf("overlay: item %q effects cannot exceed 64 entries", itemID)
	}
	subject := fmt.Sprintf("item %q effect", itemID)
	out := make([]LayerEffect, 0, len(list))
	for _, entry := range list {
		m, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("overlay: item %q effect entry must be an object", itemID)
		}
		effType, _ := m["type"].(string)
		effType = strings.TrimSpace(effType)
		if effType == "" {
			return nil, fmt.Errorf("overlay: item %q effect requires a type", itemID)
		}
		// "none" is the explicit spelling of the default state: an absent or
		// empty stack already means no effect, and naming it must stay
		// unambiguous. It cannot be combined with a real effect or carry
		// parameters, so a producer never has to guess which instruction wins.
		if effType == "none" {
			if len(list) != 1 {
				return nil, fmt.Errorf("overlay: item %q effect \"none\" cannot be combined with other effects", itemID)
			}
			if len(m) > 1 {
				return nil, fmt.Errorf("overlay: item %q effect \"none\" accepts no parameters", itemID)
			}
			continue
		}
		// Editorial image looks are payload-level shortcuts for stable stacks
		// of renderer-native effects. They decorate the image surface only;
		// scene background selection remains an independent plan-level choice.
		if stack, ok := editorialImageLook(effType); ok {
			params, hasParams := m["params"].(map[string]any)
			if len(m) > 1 && (!hasParams || len(params) != 0 || len(m) > 2) {
				return nil, fmt.Errorf("overlay: item %q effect %s does not accept parameters", itemID, effType)
			}
			out = append(out, stack...)
			continue
		}
		definition, supported := effectDefinitionFor(effType, effectSurfaceLayer)
		if !supported {
			return nil, fmt.Errorf("overlay: item %q unsupported effect type %q", itemID, effType)
		}
		params, err := mergeEffectParams(m, effType, itemID)
		if err != nil {
			return nil, err
		}
		if err := applyEffectIntensityAlias(effType, params, itemID); err != nil {
			return nil, err
		}
		if err := validateEffectParams(definition, effType, params, subject); err != nil {
			return nil, err
		}
		// Clip/image parity: pseudo-types lower to the same renderer-native
		// stack on both surfaces so a clip preset replays 1:1 on an image.
		if lowered, pseudo := lowerPseudoEffect(effType, params); pseudo {
			out = append(out, lowered...)
			continue
		}
		out = append(out, LayerEffect{Type: effType, Params: params})
	}
	return out, nil
}

// mergeEffectParams flattens the entry-level shorthand (`radius`, `amount`, …)
// into one params map and rejects the ambiguous shapes: a non-object params
// block, a key declared twice, or a property the catalog does not own.
func mergeEffectParams(m map[string]any, effType, itemID string) (map[string]any, error) {
	params := make(map[string]any)
	if rawParams, exists := m["params"]; exists {
		pMap, ok := rawParams.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("overlay: item %q effect %s params must be an object", itemID, effType)
		}
		for key, value := range pMap {
			params[key] = value
		}
	}
	for key, value := range m {
		if key == "type" || key == "params" {
			continue
		}
		if _, duplicate := params[key]; duplicate {
			return nil, fmt.Errorf("overlay: item %q effect %s repeats parameter %s", itemID, effType, key)
		}
		params[key] = value
	}
	for key := range m {
		if !layerEffectProperty(key) {
			return nil, fmt.Errorf("overlay: item %q effect %s has unsupported property %q", itemID, effType, key)
		}
	}
	return params, nil
}

// applyEffectIntensityAlias rewrites the legacy `intensity` spelling into the
// parameter each effect family actually reads. bloom/glow keep the name, so the
// converted number still has to pass validation.
func applyEffectIntensityAlias(effType string, params map[string]any, itemID string) error {
	intensity, present := params["intensity"]
	if !present {
		return nil
	}
	value, err := toFloat(intensity)
	if err != nil {
		return fmt.Errorf("overlay: item %q effect %s intensity must be a number: %w", itemID, effType, err)
	}
	switch effType {
	case "noise", "vignette":
		if _, has := params["amount"]; !has {
			params["amount"] = value
		}
	case "fractal_noise":
		if _, has := params["amplitude"]; !has {
			params["amplitude"] = value
		}
	case "bloom", "glow":
		params["intensity"] = value
	}
	return nil
}

// lowerPseudoEffect expands the pseudo-types that compile to a renderer-native
// stack, or normalizes the shorthand a native effect reads. pseudo=false means
// the effect lowers as itself.
func lowerPseudoEffect(effType string, params map[string]any) ([]LayerEffect, bool) {
	switch effType {
	case "glitch":
		amount := effectFloat(params, "amount", 0)
		seed := effectSeedValue(params)
		return []LayerEffect{
			{Type: "wave_warp", Params: map[string]any{"amplitude": 0.025 * amount, "wavelength": 0.035, "speed": 0.0, "direction": []float64{0, 1}, "wave_type": "square"}},
			{Type: "chromatic_aberration", Params: map[string]any{"red_offset": 8 * amount, "blue_offset": -8 * amount}},
			{Type: "noise", Params: map[string]any{"amount": 0.12 * amount, "seed": seed, "animated": true, "color_mode": "monochrome", "size": 1.0}},
		}, true
	case "scanlines":
		return []LayerEffect{scanlinesEffect(params)}, true
	case "banded_grain":
		intensity := effectFloat(params, "intensity", 0)
		speed := effectFloat(params, "speed", 0)
		seed := effectSeedValue(params)
		return []LayerEffect{{Type: "noise", Params: map[string]any{"amount": math.Min(1, intensity/4), "size": 1.0, "seed": seed, "animated": speed > 0, "color_mode": "monochrome"}}}, true
	case "black_and_white":
		return []LayerEffect{blackAndWhiteEffect(effectFloat(params, "amount", 1))}, true
	case "retro_tv":
		return retroTvStack(params), true
	case "film_halation":
		return []LayerEffect{{Type: "halation", Params: filmHalationParams(params)}}, true
	case "anamorphic_streak":
		return anamorphicStreakStack(params), true
	case "chromatic_aberration":
		return chromaticAberrationShorthand(effType, params)
	}
	return nil, false
}

// chromaticAberrationShorthand lowers `amount` to a symmetric split; an
// explicit red_offset keeps full control and is lowered as authored.
func chromaticAberrationShorthand(effType string, params map[string]any) ([]LayerEffect, bool) {
	if _, has := params["red_offset"]; has {
		return nil, false
	}
	raw, ok := params["amount"]
	if !ok {
		return nil, false
	}
	amount, err := toFloat(raw)
	if err != nil {
		return nil, false
	}
	return []LayerEffect{{Type: effType, Params: map[string]any{"red_offset": amount, "blue_offset": -amount}}}, true
}

// effectFloat reads an optional numeric effect param, keeping the catalog's
// documented fallback when the entry omits it or carries a non-number.
func effectFloat(params map[string]any, key string, fallback float64) float64 {
	if value, present := params[key]; present {
		if n, err := toFloat(value); err == nil {
			return n
		}
	}
	return fallback
}

func effectSeedValue(params map[string]any) int {
	seed := 0
	if value, present := params["seed"]; present {
		if n, err := toInt(value); err == nil {
			seed = n
		}
	}
	return seed
}
