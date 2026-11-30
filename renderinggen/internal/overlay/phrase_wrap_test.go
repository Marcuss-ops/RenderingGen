package overlay

import (
	"strings"
	"testing"
)

// TestWrapPhraseByPixelBudgetKeepsEveryLineInsideTheBudget pins the invariant
// the phrase path relies on: every emitted line fits the renderer-space budget
// and wrapping never drops or reorders a character. A token wider than the box
// may be split at rune boundaries, so the check compares the non-space
// character stream rather than word boundaries. The wrapper is shared by
// text_spec (rendered phrase cards) and style_geometry (layout measurement), so
// a regression here changes both the picture and the box height.
func TestWrapPhraseByPixelBudgetKeepsEveryLineInsideTheBudget(t *testing.T) {
	const maxWidth = 420.0
	const fontSize = 32.0
	text := "Le decisioni dei consumatori reagiscono ai prezzi " +
		"anche quando una parolainesistentementelunga compare nel testo. " +
		"日本語のテキストも折り返す必要があります。"

	wrapped, lineCount := wrapPhraseByPixelBudget(text, maxWidth, fontSize)
	if lineCount < 3 {
		t.Fatalf("text wrapped to %d lines, want at least 3: %q", lineCount, wrapped)
	}
	lines := strings.Split(wrapped, "\n")
	if len(lines) != lineCount {
		t.Fatalf("line count = %d, want %d: %q", lineCount, len(lines), wrapped)
	}
	for index, line := range lines {
		if width := estimatedTextWidth(line, fontSize); width > maxWidth+0.001 {
			t.Fatalf("line %d is %.2f px wide, budget is %.2f: %q", index, width, maxWidth, line)
		}
	}
	gotChars := strings.Join(strings.Fields(wrapped), "")
	wantChars := strings.Join(strings.Fields(text), "")
	if gotChars != wantChars {
		t.Fatalf("wrapping changed the character stream:\n got %q\nwant %q", gotChars, wantChars)
	}
}

// TestWrapPhraseByPixelBudgetSplitsAnUnbreakableWord: a single token wider
// than the box must be split at rune boundaries instead of overflowing.
func TestWrapPhraseByPixelBudgetSplitsAnUnbreakableWord(t *testing.T) {
	const maxWidth = 120.0
	const fontSize = 32.0
	word := strings.Repeat("W", 20)
	wrapped, lineCount := wrapPhraseByPixelBudget(word, maxWidth, fontSize)
	lines := strings.Split(wrapped, "\n")
	if lineCount < 2 || len(lines) != lineCount {
		t.Fatalf("unbreakable word produced %d lines (%q), want at least 2", lineCount, wrapped)
	}
	for index, line := range lines {
		if width := estimatedTextWidth(line, fontSize); width > maxWidth+0.001 {
			t.Fatalf("split line %d is %.2f px wide, budget is %.2f: %q", index, width, maxWidth, line)
		}
	}
	if strings.Join(lines, "") != word {
		t.Fatalf("splitting changed the word: %q", wrapped)
	}
}

// TestWrapPhraseByPixelBudgetPreservesAuthoredBreaks: explicit newlines are
// paragraph boundaries, never collapsed by the wrapper.
func TestWrapPhraseByPixelBudgetPreservesAuthoredBreaks(t *testing.T) {
	text := "prima riga\nseconda riga con più parole della prima"
	wrapped, lineCount := wrapPhraseByPixelBudget(text, 200, 32)
	lines := strings.Split(wrapped, "\n")
	if lineCount != len(lines) {
		t.Fatalf("line count = %d, want %d: %q", lineCount, len(lines), wrapped)
	}
	if len(lines) < 2 || lines[0] != "prima riga" {
		t.Fatalf("authored break was lost: %q", wrapped)
	}
}

// TestWrapPhraseByPixelBudgetFallsBackToTheCaptionPolicy: without geometry the
// wrapper delegates to the single 25-column policy instead of inventing a
// second empty-budget behaviour.
func TestWrapPhraseByPixelBudgetFallsBackToTheCaptionPolicy(t *testing.T) {
	text := "una frase abbastanza lunga da superare il limite di venticinque colonne"
	got, gotLines := wrapPhraseByPixelBudget(text, 0, 32)
	want, wantLines := wrapPhraseAt25(text)
	if got != want || gotLines != wantLines {
		t.Fatalf("fallback = (%q, %d), want the 25-column policy (%q, %d)", got, gotLines, want, wantLines)
	}
}
