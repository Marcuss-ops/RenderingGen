package motion

import "sort"

// PhraseMotionClass is the length class a catalog motion declares for phrase
// copy. It is derived from the target declarations only, never from the id.
type PhraseMotionClass int

const (
	// PhraseMotionNone is not a phrase entrance at all.
	PhraseMotionNone PhraseMotionClass = iota
	// PhraseMotionShort is authored for 1-5 word lines and must not be used
	// on a 6+ word phrase.
	PhraseMotionShort
	// PhraseMotionLong is a long/important phrase entrance.
	PhraseMotionLong
	// PhraseMotionBoth explicitly opts into both lanes. The web family does.
	PhraseMotionBoth
)

// ClassifyPhraseMotion is the ONE short/long/both classification of the phrase
// catalog. A short gesture opts into long copy by declaring
// `important_phrase` or `long_phrase`; without that opt-in it stays short-only.
func ClassifyPhraseMotion(definition *MotionDefinition) PhraseMotionClass {
	if definition == nil {
		return PhraseMotionNone
	}
	targets := definition.Targets
	// Specialized content never enters a generic phrase lane: a motion that
	// also declares metric/date/entity ownership is ambiguous, exactly as the
	// admission gate's deny-first rule says.
	if containsMotionString(targets, "metric") ||
		containsMotionString(targets, "date") ||
		containsMotionString(targets, "entity") {
		return PhraseMotionNone
	}
	short := containsMotionString(targets, "short_phrase")
	long := containsMotionString(targets, "important_phrase") ||
		containsMotionString(targets, "long_phrase")
	if short {
		if long {
			return PhraseMotionBoth
		}
		return PhraseMotionShort
	}
	if long ||
		containsMotionString(targets, "phrase") ||
		containsMotionString(targets, "text") {
		return PhraseMotionLong
	}
	return PhraseMotionNone
}

// PhraseMotionIsShortOnly reports whether a catalog motion declares itself as
// a short-phrase entrance and nothing that makes it valid on long copy.
func PhraseMotionIsShortOnly(definition *MotionDefinition) bool {
	return ClassifyPhraseMotion(definition) == PhraseMotionShort
}

// PhraseMotionAdmitsWords reports whether a motion may animate a phrase of the
// given length. `words == 0` means the caller could not measure the line and
// asks for the long-safe subset.
func PhraseMotionAdmitsWords(definition *MotionDefinition, words int) bool {
	shortClass := words > 0 && words <= 5
	switch ClassifyPhraseMotion(definition) {
	case PhraseMotionBoth:
		return true
	case PhraseMotionShort:
		return shortClass
	case PhraseMotionLong:
		return !shortClass
	default:
		return false
	}
}

// PhraseMotionIDsForWords is the canonical phrase-entrance projection: every
// selectable catalog motion whose declared class fits the line's length. It
// reads the whole canonical registry, not the catalog's legacy certification
// corpus, so the picker, the runtime fallback and the admission gate cannot
// drift onto different lists.
//
// The result is sorted so a build of the same catalog produces the same order
// and the fallback hash is stable across runs.
func PhraseMotionIDsForWords(words int) []string {
	ids := Registry.List()
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] || !Registry.Selectable(id) {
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
		if !PhraseMotionAdmitsWords(&declarative.Definition, words) {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
