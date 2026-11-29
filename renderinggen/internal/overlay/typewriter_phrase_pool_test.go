package overlay

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// The typewriter family exists in two halves, and the split is the whole point:
// every short gesture must not appear in the long/important-phrase picker and
// every long one must not appear in the short picker. The pool is a flat list,
// so nothing but `targets` keeps them apart — an entry tagged `short_phrase`
// is grouped into the short use case alone, and an untagged phrase motion into
// the long one. Both the 2D and the 3D gestures are pinned here: the pack
// renders fifteen 2D and fourteen 3D clips, and all of them must survive the
// catalog round trip into the two pickers.
var (
	typewriterShortIDs = []string{
		"typewriter_glyph_drift_short",
		"typewriter_glyph_square_short",
		"typewriter_impact_push_short",
		"typewriter_rapid_fire_short",
		"typewriter_slow_type_short",
		"typewriter_soft_glide_short",
		"typewriter_staccato_short",
		"typewriter_word_burst_short",
		"typewriter_word_lift_short",
		"typewriter_word_step_short",
		"typewriter3d_yaw_flip_short",
		"typewriter3d_pitch_lift_short",
		"typewriter3d_roll_settle_short",
		"typewriter3d_z_bounce_short",
		"typewriter3d_orbit_short",
		"typewriter3d_hero_pull_short",
		"typewriter3d_parallax_split_short",
		"typewriter3d_camera_whip_short",
	}
	typewriterLongIDs = []string{
		"typewriter_breath_long",
		"typewriter_editorial_line_long",
		"typewriter_glyph_wrap_long",
		"typewriter_soft_edge_long",
		"typewriter_terminal_block_long",
		"typewriter3d_depth_push_long",
		"typewriter3d_card_swing_long",
		"typewriter3d_dolly_settle_long",
		"typewriter3d_spin_in_long",
		"typewriter3d_camera_rise_long",
		"typewriter3d_iso_slide_long",
	}
)

func useCaseMotionIDs(t *testing.T, id string) []string {
	t.Helper()
	for _, useCase := range CompiledRuntimeAnimationCatalog().UseCases {
		if useCase.ID == id {
			return useCase.MotionIDs
		}
	}
	t.Fatalf("runtime animation catalog has no %q use case", id)
	return nil
}

func typewriterIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if strings.HasPrefix(id, "typewriter_") || strings.HasPrefix(id, "typewriter3d_") {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func assertSameIDs(t *testing.T, got, want []string) {
	t.Helper()
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if strings.Join(got, ",") != strings.Join(sorted, ",") {
		t.Fatalf("motion ids = %v, want %v", got, sorted)
	}
}

func TestTypewriterMotionSplitByPhraseLength(t *testing.T) {
	short := typewriterIDs(useCaseMotionIDs(t, "short_important_phrase"))
	long := typewriterIDs(useCaseMotionIDs(t, "important_phrase"))
	assertSameIDs(t, short, typewriterShortIDs)
	assertSameIDs(t, long, typewriterLongIDs)

	// A phrase motion carries no typography: the runtime picks font, size and
	// colour, so a pool entry that set them would override the job's style.
	for _, id := range append(append([]string{}, short...), long...) {
		definition, err := resolveMotionDefinition(id)
		if err != nil || definition == nil {
			t.Fatalf("%s: not resolvable from the catalog: %v", id, err)
		}
		if len(definition.LayerComponents) != 0 || definition.ImageRecipe != nil {
			t.Fatalf("%s: carries layer components; the pool entry must be animation only", id)
		}
		if definition.Unit == "" {
			t.Fatalf("%s: has no selector unit", id)
		}
		if len(definition.TextAnimators) == 0 {
			t.Fatalf("%s: animates nothing", id)
		}
		for _, animator := range definition.TextAnimators {
			if animator.Selector.Kind != definition.Unit {
				t.Fatalf("%s/%s: selector kind %q disagrees with the motion unit %q",
					id, animator.ID, animator.Selector.Kind, definition.Unit)
			}
			if animator.Selector.Stagger == 0 {
				t.Fatalf("%s/%s: no stagger, so the phrase would appear at once", id, animator.ID)
			}
			if len(animator.Properties) == 0 {
				t.Fatalf("%s/%s: no properties", id, animator.ID)
			}
			for _, property := range animator.Properties {
				switch property.Property {
				case "opacity", "position", "position_x", "position_y", "scale", "scale_x", "scale_y", "tracking":
				default:
					t.Fatalf("%s/%s: property %q is outside the GPU text-animator set",
						id, animator.ID, property.Property)
				}
			}
		}
	}
}

// TestLongPhraseRuntimeFallbackNeverSelectsShortOnlyGestures pins the runtime
// default, not only the picker: an important phrase without motion_id must get
// a long-compatible entrance even when the legacy pool still carries the short
// typewriter gestures.
func TestLongPhraseRuntimeFallbackNeverSelectsShortOnlyGestures(t *testing.T) {
	longText := "this is a long phrase with seven words"
	longPool := runtimeDefaultPhrasePoolForWords(longText)
	if len(longPool) == 0 {
		t.Fatal("runtime long-phrase fallback is empty")
	}
	if canonical := motion.PhraseMotionIDsForWords(6); len(longPool) != len(canonical) {
		t.Fatalf("fallback pool has %d entries, canonical long projection has %d", len(longPool), len(canonical))
	}
	if containsString(longPool, "typewriter_glyph_drift_short") {
		t.Fatal("long fallback still contains the short-only typewriter gesture")
	}
	for i := 0; i < 512; i++ {
		id := runtimeDefaultPhraseMotionID(
			&semanticPlan{PlanID: "plan", VideoID: "video"},
			fmt.Sprintf("phrase-%d", i),
			longText,
			300,
		)
		if id == "" {
			t.Fatal("runtime fallback returned an empty motion")
		}
		definition, err := resolveMotionDefinition(id)
		if err != nil || definition == nil {
			t.Fatalf("fallback motion %q is not resolvable: %v", id, err)
		}
		if motion.PhraseMotionIsShortOnly(definition) {
			t.Fatalf("fallback selected short-only motion %q for a long phrase", id)
		}
	}
}

// A short phrase must keep the short-compatible projection; the fallback and
// the picker now read the same length class, not one flat legacy pool.
func TestShortPhraseRuntimeFallbackStaysInTheShortPool(t *testing.T) {
	const shortText = "three word phrase"
	shortPool := runtimeDefaultPhrasePoolForWords(shortText)
	if len(shortPool) == 0 {
		t.Fatal("runtime short-phrase pool is empty")
	}
	for i := 0; i < 512; i++ {
		id := runtimeDefaultPhraseMotionID(
			&semanticPlan{PlanID: "plan", VideoID: "video"},
			fmt.Sprintf("short-%d", i),
			shortText,
			300,
		)
		if !containsString(shortPool, id) {
			t.Fatalf("short fallback selected %q outside the 3-word pool", id)
		}
	}
}

// TestRuntimeFallbackRespectsDeclaredDurationBounds pins the last-resort
// selection to the layer it animates: at 45 frames the short pool still holds
// entrances with an `enter` that fits but a declared 60-frame minimum, so the
// bound, not the entrance length, is what must reject them.
func TestRuntimeFallbackRespectsDeclaredDurationBounds(t *testing.T) {
	const budget = int64(45)
	pool := runtimeDefaultPhrasePoolForWords("three word phrase")
	guarded := 0
	for _, id := range pool {
		definition, err := resolveMotionDefinition(id)
		if err == nil && definition != nil && int64(definition.Enter) <= budget &&
			definition.DurationBounds != nil && definition.DurationBounds.MinimumFrames > budget {
			guarded++
		}
	}
	if guarded == 0 {
		t.Fatalf("no %d-frame-compatible entrance declares a longer minimum: the bound is not exercised", budget)
	}
	for i := 0; i < 512; i++ {
		id := runtimeDefaultPhraseMotionID(
			&semanticPlan{PlanID: "plan", VideoID: "video"},
			fmt.Sprintf("short-card-%d", i),
			"three word phrase",
			budget,
		)
		if id == "" {
			t.Fatal("runtime fallback returned an empty motion")
		}
		definition, err := resolveMotionDefinition(id)
		if err != nil || definition == nil {
			t.Fatalf("fallback motion %q is not resolvable: %v", id, err)
		}
		if int64(definition.Enter) > budget {
			t.Fatalf("fallback selected %q with a %d-frame entrance for a %d-frame card", id, definition.Enter, budget)
		}
		if bounds := definition.DurationBounds; bounds != nil && bounds.MinimumFrames > budget {
			t.Fatalf("fallback selected %q with a %d-frame minimum for a %d-frame card", id, bounds.MinimumFrames, budget)
		}
	}
}

func TestTypewriterMotionsAreInThePhrasePool(t *testing.T) {
	pool := canonicalPhrasePool(t)
	for _, id := range append(append([]string{}, typewriterShortIDs...), typewriterLongIDs...) {
		if !containsString(pool, id) {
			t.Fatalf("phrase_motion_pool does not offer %q", id)
		}
	}
}
