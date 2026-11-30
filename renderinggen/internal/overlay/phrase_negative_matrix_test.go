package overlay

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// TestPhrasePickerNeverOffersLongOnlyToShortCopy closes NEG-02 at the layer
// that owns automatic selection. A long-only gesture is deliberately valid as
// an explicit producer pin on short copy (chains and summaries rely on it), but
// the short picker must never offer it: short cards draw from Short and Both
// only.
func TestPhrasePickerNeverOffersLongOnlyToShortCopy(t *testing.T) {
	options, definitions := runtimeMotionCatalog()
	groups := collectRuntimeAnimationMotionGroups(options, definitions)
	short := make(map[string]bool, len(groups.shortPhrases))
	for _, id := range groups.shortPhrases {
		short[id] = true
	}
	checked := 0
	for _, id := range groups.phrases {
		definition := definitions[id]
		if definition == nil {
			continue
		}
		if motion.ClassifyPhraseMotion(definition) != motion.PhraseMotionLong {
			continue
		}
		checked++
		if short[id] {
			t.Errorf("long-only motion %q is offered to the short picker", id)
		}
	}
	if checked == 0 {
		t.Fatal("no long-only motion was examined; the catalog classification is empty")
	}
}

// TestUnknownPhraseMotionIsRejected is NEG-04: an id that is not in the
// canonical registry must fail compilation and name the id, never fall back to
// a similar entrance.
func TestUnknownPhraseMotionIsRejected(t *testing.T) {
	raw := []byte(fmt.Sprintf(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"neg-unknown","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{"id":"p","kind":"important_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","motion_id":%q,"text":"tre parole qui","start_ms":0,"end_ms":2500}]}`, "definitely_not_a_catalog_motion"))
	_, err := CompileSemantic(raw)
	if err == nil {
		t.Fatal("an unknown motion id compiled; the plan must fail closed")
	}
	if !strings.Contains(err.Error(), "definitely_not_a_catalog_motion") {
		t.Fatalf("unknown-motion diagnostic %q does not name the id", err)
	}
}

// TestEmptyPhraseIsNotAdmitted is NEG-09: whitespace-only copy must not become
// an invisible text layer. Rejection at the contract boundary and omission by
// a producer-side gate are both accepted; a text layer is not.
func TestEmptyPhraseIsNotAdmitted(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"neg-empty","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{"id":"p","kind":"important_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","text":"   ","start_ms":0,"end_ms":2500}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		return
	}
	for _, layer := range result.Plan.Layers {
		if layer.Type == "text" && strings.TrimSpace(layer.Text) == "" {
			t.Fatalf("empty phrase produced a text layer: %+v", layer)
		}
		if layer.Type == "text" && strings.TrimSpace(layer.Text) != "" {
			t.Fatalf("empty phrase produced visible text %q", layer.Text)
		}
	}
}
