// semantic_effect_catalog.go owns the ONE declaration table of the public
// effect types and their parameter bounds. It is split out of
// semantic_effects.go so both files stay under the 800-line overlay limit;
// the lowering paths live in semantic_effects.go.
package overlay

import "math"

// effectSurface identifies where a public effect type is accepted. The two
// surfaces exist because the producer contract differs (image/shape layers
// carry an open params object, the clip adjustment stack carries flat typed
// fields), not because the effects themselves have two definitions.
type effectSurface uint8

const (
	effectSurfaceLayer effectSurface = iota
	effectSurfaceClip
)

type effectParamKind uint8

const (
	effectParamNumber effectParamKind = iota
	effectParamInteger
	effectParamUint32
	effectParamBool
)

type effectParamSpec struct {
	kind         effectParamKind
	minimum      float64
	maximum      float64
	exclusiveMin bool
}

// effectDefinition is the ONE declaration of a public effect type. This table
// replaces the former split between effectRegistry (availability), the bounds
// map in validateEffectParams and the per-type switch in resolveClipEffects.
// A new effect, a new parameter or a tightened bound is now a single edit here.
type effectDefinition struct {
	// layer and clip declare which surfaces accept the type. A type accepted
	// on both surfaces shares this parameter table.
	layer bool
	clip  bool
	// params lists the parameters the renderer understands for this type.
	// Parameters absent from the table are still allowed inside a layer's
	// `params` object (the renderer catalog may own extra fields), but the
	// clip wire validates against this list because its schema is closed.
	params map[string]effectParamSpec
	// clipRequired lists the parameters the clip schema requires. Layer
	// effects keep their historic optional-parameter contract.
	clipRequired []string
}

func effectNumber() effectParamSpec {
	return effectParamSpec{kind: effectParamNumber, maximum: math.MaxFloat64}
}

func effectBounded(min, max float64) effectParamSpec {
	return effectParamSpec{kind: effectParamNumber, minimum: min, maximum: max}
}

func effectBoundedExclusiveMin(min, max float64) effectParamSpec {
	return effectParamSpec{kind: effectParamNumber, minimum: min, maximum: max, exclusiveMin: true}
}

func effectInteger(min, max float64) effectParamSpec {
	return effectParamSpec{kind: effectParamInteger, minimum: min, maximum: max}
}

func effectSeed() effectParamSpec { return effectParamSpec{kind: effectParamUint32} }

func effectBoolean() effectParamSpec { return effectParamSpec{kind: effectParamBool} }

// effectDefinitions is the closed public vocabulary shared by every lowering
// path. Type names are the producer-visible names, so a clip pseudo-type
// (glitch, scanlines) lives beside the renderer-native ones instead of in a
// second private switch.
var effectDefinitions = map[string]effectDefinition{
	"noise": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount":   effectBounded(0, 1),
			"size":     effectBoundedExclusiveMin(0, 256),
			"seed":     effectSeed(),
			"animated": effectBoolean(),
		},
		clipRequired: []string{"amount", "size"},
	},
	"fractal_noise": {
		layer: true,
		params: map[string]effectParamSpec{
			"amplitude": effectBounded(0, 4),
			"frequency": effectBoundedExclusiveMin(0, 10),
			"octaves":   effectInteger(1, 16),
		},
	},
	"vignette": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount":   effectBounded(0, 1),
			"radius":   effectBounded(0, 1),
			"softness": effectBounded(0, 1),
		},
		clipRequired: []string{"amount", "radius", "softness"},
	},
	"gaussian_blur": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"radius": effectBounded(0, 256),
		},
		clipRequired: []string{"radius"},
	},
	"bloom": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"radius":    effectBounded(0, 256),
			"intensity": effectBounded(0, 4),
			"threshold": effectBounded(0, 1),
		},
		clipRequired: []string{"radius", "intensity"},
	},
	"glow": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"radius":    effectBounded(0, 256),
			"intensity": effectBounded(0, 4),
		},
		clipRequired: []string{"radius", "intensity"},
	},
	"chromatic_aberration": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount":      effectBounded(-128, 128),
			"red_offset":  effectNumber(),
			"blue_offset": effectNumber(),
		},
		clipRequired: []string{"amount"},
	},
	"mosaic": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"block_size": effectInteger(1, 512),
		},
		clipRequired: []string{"block_size"},
	},
	"halftone": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"size":   effectInteger(1, 128),
			"angle":  effectBounded(-3600, 3600),
			"amount": effectBounded(0, 1),
		},
		clipRequired: []string{"size", "angle", "amount"},
	},
	"sharpen": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(0, 10),
		},
		clipRequired: []string{"amount"},
	},
	"lens_distortion": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"curvature": effectBounded(-1, 1),
			"scale":     effectBounded(0.1, 4),
		},
		clipRequired: []string{"curvature"},
	},
	"banded_grain": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"intensity": effectBounded(0, 4),
			"speed":     effectBounded(-1000, 1000),
			"seed":      effectSeed(),
		},
		clipRequired: []string{"intensity"},
	},
	"glitch": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(0, 1),
			"seed":   effectSeed(),
		},
		clipRequired: []string{"amount"},
	},
	"scanlines": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount":     effectBounded(0, 0.25),
			"wavelength": effectBounded(0.002, 1),
		},
		clipRequired: []string{"amount", "wavelength"},
	},
	// black_and_white is the archival/opening treatment: amount 1.0 is full
	// desaturation, 0.0 leaves the frame untouched. It lowers to Chronon's
	// native color.saturation catalog effect with value = 1 - amount, the same
	// primitive the archive image look already renders, so a clip request and
	// an image stack never diverge on what "black and white" means.
	"black_and_white": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(0, 1),
		},
		clipRequired: []string{"amount"},
	},
	// Renderer-native effects with no surface-specific bounds. Their parameter
	// validation is limited to finiteness and colour parsing, exactly as before
	// the catalog existed.
	"drop_shadow":        {layer: true},
	"light_rays":         {layer: true},
	"threshold":          {layer: true},
	"lut_3d":             {layer: true},
	"keying":             {layer: true},
	"directional_blur":   {layer: true},
	"turbulent_displace": {layer: true},
	"wave_warp":          {layer: true},
	"displacement_map":   {layer: true},
	"corner_pin":         {layer: true},
	"mesh_warp":          {layer: true},
	"catalog":            {layer: true},
	// Cinematic film looks exposed to clips. The wire parameter names are
	// translated to the renderer's native names in resolveClipEffects; the
	// bounds below mirror Chronon's decoders.
	"retro_tv": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount":    effectBounded(0, 1),
			"intensity": effectBounded(0, 1),
			"radius":    effectBounded(0, 32),
			"size":      effectInteger(0, 32),
			"speed":     effectBounded(0, 120),
			"seed":      effectSeed(),
		},
		clipRequired: []string{"amount"},
	},
	"film_halation": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"intensity": effectBounded(0, 8),
			"threshold": effectBounded(0, 1),
			"softness":  effectBounded(0, 1),
			"radius":    effectBounded(0, 64),
		},
		clipRequired: []string{"intensity"},
	},
	"anamorphic_streak": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"intensity": effectBounded(0, 8),
			"threshold": effectBounded(0, 1),
			"softness":  effectBounded(0, 1),
			"radius":    effectBounded(0, 512),
		},
		clipRequired: []string{"intensity"},
	},
	"radial_blur": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(0, 10),
			"size":   effectInteger(0, 256),
		},
		clipRequired: []string{"amount"},
	},
	"bulge": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(-1, 1),
			"radius": effectBounded(0, 2),
		},
		clipRequired: []string{"amount"},
	},
	"echo": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"amount": effectBounded(0, 1),
			"size":   effectInteger(0, 8),
		},
		clipRequired: []string{"amount"},
	},
	"twirl": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"angle":  effectBounded(-3600, 3600),
			"radius": effectBounded(0, 2),
		},
		clipRequired: []string{"angle"},
	},
	"ripple": {
		layer: true, clip: true,
		params: map[string]effectParamSpec{
			"radius": effectBounded(0, 2),
			"amount": effectBounded(0, 1),
			"speed":  effectNumber(),
		},
		clipRequired: []string{"radius"},
	},
}
