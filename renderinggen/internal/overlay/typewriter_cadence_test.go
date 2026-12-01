package overlay

import (
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

func TestTypewriterSelectorUsesDocumentaryCadence(t *testing.T) {
	animators, err := fromTextMotionDefinitions([]motion.TextAnimatorDefinition{{
		ID:       "metric_typewriter_test-typing",
		Selector: motion.SelectorDefinition{Kind: "glyph", Stagger: 1},
	}}, 72)
	if err != nil {
		t.Fatal(err)
	}
	if len(animators) != 1 || len(animators[0].Selectors) != 1 || animators[0].Selectors[0].Start == nil {
		t.Fatalf("typewriter selector = %#v, want one timed selector", animators)
	}
	keyframes := animators[0].Selectors[0].Start.Keyframes
	if got := keyframes[len(keyframes)-1].Frame; got != 14 {
		t.Fatalf("typewriter reveal duration = %d frames, want 14 (~0.58 s at 24 fps)", got)
	}
	if got := keyframes[len(keyframes)-1].Value; got != float64(100) {
		t.Fatalf("selector final range = %v, want 100", got)
	}
}
