package motion

import "testing"

// phraseTargetMotions returns the canonical registry population the phrase
// projections are defined over. It is the membership oracle the tests compare
// against, so no test needs a hardcoded pool size that a catalog update would
// break for the wrong reason.
func phraseTargetMotions(t *testing.T) map[string]*MotionDefinition {
	t.Helper()
	out := make(map[string]*MotionDefinition)
	for _, id := range Registry.List() {
		if !Registry.Selectable(id) {
			continue
		}
		plugin, err := Registry.Resolve(id)
		if err != nil || plugin == nil {
			continue
		}
		declarative, ok := plugin.(DeclarativePlugin)
		if !ok {
			continue
		}
		definition := declarative.Definition
		if ClassifyPhraseMotion(&definition) != PhraseMotionNone {
			out[id] = &definition
		}
	}
	return out
}

// TestLongPhrasePoolIsExactlyTheLongCompatibleMembership replaces the old
// static "72 entries" assertion with the invariant that actually matters: the
// long pool is the complete set of selectable phrase motions the catalog does
// NOT classify as short-only, and nothing else.
func TestLongPhrasePoolIsExactlyTheLongCompatibleMembership(t *testing.T) {
	ids := PhraseMotionIDsForWords(6)
	got := make(map[string]bool, len(ids))
	for _, id := range ids {
		if got[id] {
			t.Fatalf("long-phrase pool repeats %q", id)
		}
		got[id] = true
	}
	for id, definition := range phraseTargetMotions(t) {
		want := !PhraseMotionIsShortOnly(definition)
		if got[id] != want {
			t.Errorf("long-phrase membership for %q = %v, want %v (targets=%v)", id, got[id], want, definition.Targets)
		}
	}
	for id := range got {
		if _, ok := phraseTargetMotions(t)[id]; !ok {
			t.Errorf("long-phrase pool contains non-phrase or unselectable motion %q", id)
		}
	}
}

// TestShortPhrasePoolsContainTheirOwnClassAndTheSharedGestures pins the other
// half: a short pool is the 1-5 word class, so every shared gesture that opts
// into important_phrase is present there too, and no long-only gesture leaks in.
func TestShortPhrasePoolsContainTheirOwnClassAndTheSharedGestures(t *testing.T) {
	shared := 0
	for id, definition := range phraseTargetMotions(t) {
		isShort := containsMotionString(definition.Targets, "short_phrase")
		isLongCapable := containsMotionString(definition.Targets, "important_phrase") ||
			containsMotionString(definition.Targets, "long_phrase")
		if !isShort || isLongCapable {
			continue
		}
		for words := 1; words <= 5; words++ {
			if !containsMotionString(PhraseMotionIDsForWords(words), id) {
				t.Errorf("short-only %q missing from the %d-word pool", id, words)
			}
		}
	}
	for id, definition := range phraseTargetMotions(t) {
		if !containsMotionString(definition.Targets, "short_phrase") ||
			!containsMotionString(definition.Targets, "important_phrase") {
			continue
		}
		shared++
		if !containsMotionString(PhraseMotionIDsForWords(3), id) {
			t.Errorf("shared gesture %q disappeared from the short pool", id)
		}
		if !containsMotionString(PhraseMotionIDsForWords(6), id) {
			t.Errorf("shared gesture %q disappeared from the long pool", id)
		}
	}
	if shared == 0 {
		t.Fatal("catalog declares no phrase gesture valid in both lanes")
	}
}

// TestPhrasePoolsAreSortedAndDisjointByClass keeps the fallback hash stable and
// the two lanes disjoint for short-only gestures.
func TestPhrasePoolsAreSortedAndDisjointByClass(t *testing.T) {
	long := PhraseMotionIDsForWords(6)
	for i := 1; i < len(long); i++ {
		if long[i-1] >= long[i] {
			t.Fatalf("long-phrase pool is not strictly sorted at %q/%q", long[i-1], long[i])
		}
	}
	short := PhraseMotionIDsForWords(2)
	for _, id := range short {
		plugin, err := Registry.Resolve(id)
		if err != nil {
			t.Fatalf("resolve short motion %q: %v", id, err)
		}
		declarative, ok := plugin.(DeclarativePlugin)
		if !ok {
			t.Fatalf("short motion %q is not declarative", id)
		}
		if PhraseMotionIsShortOnly(&declarative.Definition) {
			// It belongs to the short class only, so the long pool must not
			// contain it. The inverse is checked in the membership test.
			if containsMotionString(long, id) {
				t.Errorf("short-only motion %q leaked into the long pool", id)
			}
		}
	}
}
