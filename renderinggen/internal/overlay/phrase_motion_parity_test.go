package overlay

import (
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

// TestPhrasePickerAndCanonicalProjectionAgree is the parity gate PHRASEMOT-01
// and PHRASEMOT-08 require: the long/short picker is not a second
// classification. Its two groups must equal, member for member, the canonical
// projection the runtime fallback and the admission gate use.
func TestPhrasePickerAndCanonicalProjectionAgree(t *testing.T) {
	options, definitions := runtimeMotionCatalog()
	groups := collectRuntimeAnimationMotionGroups(options, definitions)
	cases := []struct {
		name  string
		pick  []string
		words int
	}{
		{"long phrase", groups.phrases, 6},
		{"short phrase", groups.shortPhrases, 3},
	}
	for _, tc := range cases {
		canonical := motion.PhraseMotionIDsForWords(tc.words)
		picked := make(map[string]bool, len(tc.pick))
		for _, id := range tc.pick {
			picked[id] = true
		}
		expected := make(map[string]bool, len(canonical))
		for _, id := range canonical {
			expected[id] = true
		}
		for id := range expected {
			if !picked[id] {
				t.Errorf("%s picker is missing canonical motion %q", tc.name, id)
			}
		}
		for id := range picked {
			if !expected[id] {
				t.Errorf("%s picker offers non-canonical motion %q", tc.name, id)
			}
		}
	}
}

// TestPhrasePickerNeverOffersShortOnlyToLongCopy pins the cardinal defect: no
// short-only gesture can reach the long lane, while every shared gesture stays
// available in both.
func TestPhrasePickerNeverOffersShortOnlyToLongCopy(t *testing.T) {
	options, definitions := runtimeMotionCatalog()
	groups := collectRuntimeAnimationMotionGroups(options, definitions)
	long := make(map[string]bool, len(groups.phrases))
	for _, id := range groups.phrases {
		long[id] = true
	}
	shared := 0
	for _, id := range groups.shortPhrases {
		definition := definitions[id]
		if definition == nil {
			continue
		}
		class := motion.ClassifyPhraseMotion(definition)
		if class == motion.PhraseMotionShort && long[id] {
			t.Errorf("short-only motion %q is offered to the long picker", id)
		}
		if class == motion.PhraseMotionBoth {
			shared++
			if !long[id] {
				t.Errorf("shared motion %q is missing from the long picker", id)
			}
		}
	}
	if shared == 0 {
		t.Fatal("no shared short/long gesture survived the classification")
	}
}

// TestPhraseAdmissionGateMatchesTheClass covers compile-time admission: the
// lowering gate must reject exactly the class-incompatible pins, not a wider
// or narrower set.
func TestPhraseAdmissionGateMatchesTheClass(t *testing.T) {
	options, definitions := runtimeMotionCatalog()
	longText := "this is a long phrase with fifteen words to verify the admission gate rejects short"
	shortText := "four word phrase"
	for _, option := range options {
		definition := definitions[option.ID]
		if definition == nil {
			continue
		}
		class := motion.ClassifyPhraseMotion(definition)
		if class == motion.PhraseMotionNone {
			continue
		}
		longErr := validatePhraseMotionLength(option.ID, longText)
		rejectsLong := longErr != nil
		wantRejectLong := class == motion.PhraseMotionShort
		if rejectsLong != wantRejectLong {
			t.Errorf("%q long admission rejects=%v, want %v", option.ID, rejectsLong, wantRejectLong)
		}
		if err := validatePhraseMotionLength(option.ID, shortText); err != nil {
			t.Errorf("%q rejected on a 4-word phrase: %v", option.ID, err)
		}
	}
}

// TestPhraseChainLowersLinkedShortAndLongSegments is the PHRASEMOT-08 linked
// composition: a short-only gesture on a 1-5 word segment and a long-only
// gesture on a 6+ word segment must lower into one phrase_chain, sharing the
// container timeline without either class bleeding into the other lane.
func TestPhraseChainLowersLinkedShortAndLongSegments(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-linked-short-long","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,` +
		`"items":[{"id":"s1:chain-text:0","scene_id":"s1","kind":"phrase_chain","template_id":"PHRASE_CHAIN","preset_id":"phrase_default",` +
		`"text":"Boom. Instant impact.","start_ms":0,"end_ms":5400,"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_gap_us":400000,` +
		`"chain_motions":["short_phrase_burst","phrase_apple_clean_01_blur_soft_reveal"],` +
		`"chain_segments":[` +
		`{"text":"Boom. Instant impact.","motion_id":"short_phrase_burst","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":0,"duration_us":2500000},` +
		`{"text":"this is a long phrase with seven words","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":2900000,"duration_us":2500000}` +
		`]}}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("linked short+long chain must compile: %v", err)
	}
	if len(result.Plan.Layers) != 2 {
		t.Fatalf("chain layers = %d, want one per linked segment: %v", len(result.Plan.Layers), layerIDs(result.Plan.Layers))
	}
	for _, layer := range result.Plan.Layers {
		tracks, animators := 0, len(layer.TextAnimators)
		if layer.Animation != nil {
			tracks = len(layer.Animation.Tracks)
			animators += len(layer.Animation.TextAnimators)
		}
		if tracks == 0 && animators == 0 {
			t.Errorf("linked segment %q lost its entrance animation", layer.ID)
		}
	}
}

// TestPhraseChainRejectsShortOnlyMotionOnLongSegment is the negative half of
// the linked contract: the chain cannot smuggle a short-only gesture into a
// 6+ word segment just because the segment travels inside phrase_chain.
func TestPhraseChainRejectsShortOnlyMotionOnLongSegment(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-short-only-long","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,` +
		`"items":[{"id":"s1:chain-text:0","scene_id":"s1","kind":"phrase_chain","template_id":"PHRASE_CHAIN","preset_id":"phrase_default",` +
		`"text":"this is a long phrase with seven words","start_ms":0,"end_ms":5400,"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_gap_us":400000,` +
		`"chain_motions":["short_phrase_burst","short_phrase_burst"],` +
		`"chain_segments":[` +
		`{"text":"this is a long phrase with seven words","motion_id":"short_phrase_burst","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":0,"duration_us":2500000},` +
		`{"text":"short tail","motion_id":"short_phrase_burst","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":2900000,"duration_us":2500000}` +
		`]}}]}`)
	_, err := CompileSemantic(raw)
	if err == nil || !strings.Contains(err.Error(), "short-phrase-only") {
		t.Fatalf("short-only chain segment on long copy must fail with the class error, got %v", err)
	}
}

// TestRuntimeFallbackTracksTheLineLength pins the fallback to the same class
// per real word count instead of one flat pool.
func TestRuntimeFallbackTracksTheLineLength(t *testing.T) {
	short := runtimeDefaultPhrasePoolForWords("three word phrase")
	long := runtimeDefaultPhrasePoolForWords("this is a long phrase with seven words")
	if len(short) == 0 || len(long) == 0 {
		t.Fatal("phrase fallback pools must not be empty")
	}
	for _, id := range short {
		definition, err := resolveMotionDefinition(id)
		if err != nil || definition == nil {
			t.Fatalf("short fallback motion %q is not resolvable: %v", id, err)
		}
		if motion.ClassifyPhraseMotion(definition) == motion.PhraseMotionLong {
			t.Errorf("short fallback offers long-only motion %q", id)
		}
	}
	for _, id := range long {
		definition, err := resolveMotionDefinition(id)
		if err != nil || definition == nil {
			t.Fatalf("long fallback motion %q is not resolvable: %v", id, err)
		}
		if motion.ClassifyPhraseMotion(definition) == motion.PhraseMotionShort {
			t.Errorf("long fallback offers short-only motion %q", id)
		}
	}
}
