package overlay

import (
	"sort"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// defaultMotionSource is one declarative rule that projects the canonical
// motion catalog onto an automatic-selection pool. Every pool in the overlay
// is built from this table, so adding a family or retiring an id is a one-line
// change in ONE place and the parity test covers all pools at once.
type defaultMotionSource struct {
	name        string
	families    []string // categories/families selected through the registry
	extra       []string // explicit ids appended after selection
	target      string   // Target* admission filter; empty = no admission filter
	dropRetired bool     // exclude retiredEntityCaptionMotions
	extraStyles bool     // append premiumEntityStyles caption motions
	entityRule  bool     // require entityCaptionMotionSelectable (caption animation)
}

var defaultMotionSources = []defaultMotionSource{
	{
		name:     "image",
		families: []string{"overlay_v3_image", "image_25d_clean_v1", "editorial_image_v1"},
		extra:    cameraPanMotionIDs,
	},
	{
		name:        "caption",
		target:      TargetCaption,
		dropRetired: true,
	},
	{
		name:        "entity_caption",
		families:    []string{"entity_caption_v1", "trump_entity_text_v1", "entity_card_v1"},
		dropRetired: true,
		extraStyles: true,
		entityRule:  true,
	},
}

func buildDefaultMotionPool(src defaultMotionSource) []string {
	candidates := defaultMotionCandidates(src)
	pool := candidates[:0]
	for _, id := range candidates {
		if defaultMotionAdmitted(src, id) {
			pool = append(pool, id)
		}
	}
	sort.Strings(pool)
	return motion.CompactMotionIDs(pool)
}

func defaultMotionCandidates(src defaultMotionSource) []string {
	var candidates []string
	for _, family := range src.families {
		candidates = append(candidates, motion.Registry.SelectableCategoryMotionIDs(family)...)
	}
	candidates = append(candidates, src.extra...)
	if src.target != "" && len(src.families) == 0 {
		// Catalog-wide projection (e.g. caption): walk the registry once.
		for _, id := range motion.Registry.List() {
			if motionAdmitsTarget(id, src.target) {
				candidates = append(candidates, id)
			}
		}
	}
	if src.extraStyles {
		for _, style := range premiumEntityStyles {
			if entityCaptionMotionSelectable(style.CaptionMotionID) {
				candidates = append(candidates, style.CaptionMotionID)
			}
		}
	}
	return candidates
}

func defaultMotionAdmitted(src defaultMotionSource, id string) bool {
	if src.dropRetired {
		if _, retired := retiredEntityCaptionMotions[id]; retired {
			return false
		}
	}
	if src.entityRule && !entityCaptionMotionSelectable(id) {
		return false
	}
	if src.target != "" && !motionAdmitsTarget(id, src.target) {
		return false
	}
	return true
}

func buildDefaultMotionPools() map[string][]string {
	out := make(map[string][]string, len(defaultMotionSources))
	for _, src := range defaultMotionSources {
		out[src.name] = buildDefaultMotionPool(src)
	}
	return out
}

// defaultMotionPools is the single projection of the motion catalog onto the
// automatic-selection pools. The package-level vars other files read are views
// of this map.
var defaultMotionPools = buildDefaultMotionPools()
