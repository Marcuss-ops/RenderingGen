package overlay

import "testing"

// TestLongImportantPhraseRejectsShortOnlyMotion pins the compile-time half of
// the long/short alignment: the picker already keeps short-only gestures out of
// the long category, so a producer pin must not be able to bypass that rule.
// Shared web gestures and long-only gestures stay valid; short phrases keep the
// short family.
func TestLongImportantPhraseRejectsShortOnlyMotion(t *testing.T) {
	preset, err := resolveOfficialPreset(PhraseDefaultPresetID, string(PresetText))
	if err != nil {
		t.Fatalf("resolve phrase preset: %v", err)
	}
	cases := []struct {
		name    string
		text    string
		motion  string
		wantErr bool
	}{
		{
			name:    "short-only on a long phrase",
			text:    "this is a long phrase with more than five words",
			motion:  "typewriter_glyph_drift_short",
			wantErr: true,
		},
		{
			name:   "shared web gesture on a long phrase",
			text:   "this is a long phrase with more than five words",
			motion: "short_phrase_web_aperture_scan",
		},
		{
			name:   "long-only gesture on a long phrase",
			text:   "this is a long phrase with more than five words",
			motion: "typewriter_glyph_wrap_long",
		},
		{
			name:   "short-only on a short phrase",
			text:   "three words only",
			motion: "typewriter_glyph_drift_short",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := semanticItem{
				ID: "phrase-length", Kind: string(KindImportantPhrase),
				Template: "IMPORTANT_PHRASE", Text: tc.text, MotionID: tc.motion,
				StartMS: 0, EndMS: 3000,
			}
			ri := resolvedItem{
				Item: item, Kind: KindImportantPhrase, Preset: preset,
				PresetID: preset.ID, Start: 0, End: 72,
			}
			src := &semanticPlan{Width: 1920, Height: 1080}
			_, err := resolveTextSpec(ri, src)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("motion %q must be rejected on %q", tc.motion, tc.text)
				}
				return
			}
			if err != nil {
				t.Fatalf("motion %q must remain valid on %q: %v", tc.motion, tc.text, err)
			}
		})
	}
}
