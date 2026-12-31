package overlay

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/motion"
)

func TestDocumentaryPhraseHighlightingLowersSemanticSpans(t *testing.T) {
	ids := make([]string, 0, 15)
	for _, id := range motion.Registry.CategoryMotionIDs("documentary_highlighting_v1") {
		if strings.HasPrefix(id, "doc_") {
			ids = append(ids, id)
		}
	}
	if len(ids) != 15 {
		t.Fatalf("documentary highlighting catalog has %d native presets, want 15", len(ids))
	}
	phraseByID := map[string]string{
		"doc_01_yellow_marker_sweep":         "La chiusura delle indagini non equivale a una condanna.",
		"doc_02_multiline_stagger_highlight": "Le parti possono contestare gli accertamenti con consulenze tecniche.",
		"doc_03_documentary_quote_marker":    "Ogni reperto va valutato nel contesto e con verifiche incrociate.",
		"doc_04_archival_source_highlight":   "Le relazioni di stampa vanno distinte dagli atti ufficiali depositati.",
		"doc_05_selective_phrase_tracking":   "La traccia controversa resta oggetto di valutazioni tecniche contrapposte.",
		"doc_06_red_keyword_punch":           "Nessun singolo reperto dimostra da solo una responsabilità.",
		"doc_07_word_impact_reveal":          "Le nuove ipotesi investigative restano da verificare nel contraddittorio.",
		"doc_08_mixed_font_emphasis":         "Le sentenze definitive vanno separate dalle indagini ancora aperte.",
		"doc_09_cinematic_underline_draw":    "La procura può valutare processo, archiviazione o ulteriori integrazioni.",
		"doc_10_selective_contrast_focus":    "Ogni consulenza va letta insieme ai metodi e ai suoi limiti.",
		"doc_11_headline_cinematic_zoom":     "Le memorie difensive aprono una fase, non anticipano una decisione.",
		"doc_12_quote_line_by_line_reveal":   "La presunzione di innocenza accompagna ogni indagato fino alla sentenza definitiva.",
		"doc_13_analog_scanner_highlight":    "La memoria di Chiara Poggi merita un racconto rispettoso e sobrio.",
		"doc_14_dual_highlight_sequence":     "Fonti processuali e cronologia aiutano a distinguere fatti e interpretazioni.",
		"doc_15_documentary_source_focus":    "Ogni affermazione del copione deve poggiare su fonti verificabili.",
	}
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			phraseText := phraseByID[id]
			raw := []byte(fmt.Sprintf(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"highlight-%[1]s","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"background":{"kind":"color","color":[1,1,1,1]},"items":[{"id":"phrase","kind":"important_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","motion_id":%[2]q,"text":%[3]q,"start_ms":0,"end_ms":5000}]}`, id, id, phraseText))
			result, err := CompileSemantic(raw)
			if err != nil {
				t.Fatalf("compile %q: %v", id, err)
			}
			var phrase *Layer
			for i := range result.Plan.Layers {
				if result.Plan.Layers[i].ID == "phrase" && result.Plan.Layers[i].Type == "text" {
					phrase = &result.Plan.Layers[i]
					break
				}
			}
			if phrase == nil || len(phrase.TextSpans) == 0 || phrase.Animation == nil || len(phrase.Animation.Tracks) == 0 {
				t.Fatalf("%q did not lower exact target spans and a phrase entrance: %+v", id, phrase)
			}
			if id == "doc_14_dual_highlight_sequence" && len(phrase.TextSpans) != 2 {
				t.Fatalf("dual highlight lowered %d target spans, want 2", len(phrase.TextSpans))
			}
			if id == "doc_08_mixed_font_emphasis" {
				for _, span := range phrase.TextSpans {
					style, _ := span["style"].(map[string]any)
					if style["font"] != "assets/fonts/PlayfairDisplay-Italic.ttf" {
						t.Fatalf("mixed-font span lost its alternate family: %+v", span)
					}
					if color, _ := style["color"].(string); color == "" || strings.EqualFold(color, "#FFFFFF") {
						t.Fatalf("mixed-font span has no readable colour: %+v", span)
					}
				}
			}
			markerCount := 0
			for _, layer := range result.Plan.Layers {
				if strings.HasPrefix(layer.ID, "phrase-marker-") && layer.Type == "shape" && layer.Animation != nil {
					markerCount++
					if len(layer.Position) != 2 || len(layer.Size) != 2 {
						t.Fatalf("marker %q lost its absolute geometry", layer.ID)
					}
					centerX := layer.Position[0] + layer.Size[0]/2
					centerY := layer.Position[1] + layer.Size[1]/2
					if centerX < 0 || centerX > 1280 || centerY < 0 || centerY > 720 {
						t.Fatalf("marker %q is outside the canvas: center=(%.1f,%.1f)", layer.ID, centerX, centerY)
					}
					if centerX < 350 || centerX > 930 {
						t.Fatalf("marker %q is not aligned to the centered text: center=(%.1f,%.1f)", layer.ID, centerX, centerY)
					}
				}
			}
			if id != "doc_07_word_impact_reveal" && markerCount == 0 {
				t.Fatalf("%q did not lower its animated marker shape", id)
			}
			if id == "doc_07_word_impact_reveal" && len(phrase.TextAnimators) == 0 {
				t.Fatal("word impact did not lower its per-word animator")
			}
			if id == "doc_12_quote_line_by_line_reveal" && len(phrase.TextAnimators) == 0 {
				t.Fatal("line reveal did not lower its line animator")
			}
			wire, err := result.Plan.Marshal()
			if err != nil {
				t.Fatalf("marshal %q: %v", id, err)
			}
			var document struct {
				Layers []struct {
					ID    string            `json:"id"`
					Spans []json.RawMessage `json:"spans"`
				} `json:"layers"`
			}
			if err := json.Unmarshal(wire, &document); err != nil {
				t.Fatalf("decode wire plan: %v", err)
			}
			for _, layer := range document.Layers {
				if layer.ID == "phrase" && len(layer.Spans) == len(phrase.TextSpans) {
					return
				}
			}
			t.Fatalf("%q lost semantic spans in Chronon wire plan", id)
		})
	}
}

func TestDocumentaryMarkerConvertsZeroOffsetScreenSpaceToCanvasCenter(t *testing.T) {
	const phrase = "Fatti e interpretazioni"
	text := Layer{
		ID: "phrase", Type: "text", Text: phrase, Position: []float64{0, 0},
		Size: []float64{800, 180}, ScreenSpace: true, DurationFrames: 120,
		Style: &LayerStyle{FontSize: 72, Fill: "#FFFFFF"},
	}
	target := documentaryTarget{start: 0, end: len("Fatti"), line: 0, value: "Fatti"}
	markers := documentaryMarker(text, &semanticPlan{Width: 1280, Height: 720}, "doc_14_dual_highlight_sequence", target, 0)
	if len(markers) != 1 {
		t.Fatalf("markers=%d, want 1", len(markers))
	}
	marker := markers[0]
	centerX := marker.Position[0] + marker.Size[0]/2
	centerY := marker.Position[1] + marker.Size[1]/2
	if centerX < 350 || centerX > 930 || centerY < 250 || centerY > 470 {
		t.Fatalf("zero-offset screen-space marker is not aligned to centered text: center=(%.1f,%.1f)", centerX, centerY)
	}
}

func TestDocumentaryMarkerUsesRenderedGlyphAdvancesAndLinePitch(t *testing.T) {
	const phrase = "Mille immagini larghe\nper una frase molto lunga\nche attraversa il video"
	text := Layer{
		ID: "phrase", Type: "text", Text: phrase, Position: []float64{640, 360},
		Size: []float64{1000, 360}, ScreenSpace: true, DurationFrames: 120,
		Style: &LayerStyle{Font: "/missing/test-font.ttf", FontSize: 72, Fill: "#FFFFFF", Tracking: 1.5},
	}
	targets, _ := documentaryTargets(phrase, "doc_02_multiline_stagger_highlight")
	if len(targets) != 3 {
		t.Fatalf("targets=%d, want one marker for each of the three wrapped lines", len(targets))
	}
	plan := &semanticPlan{Width: 1280, Height: 720}
	markers := make([]Layer, 0, len(targets))
	for i, target := range targets {
		markers = append(markers, documentaryMarker(text, plan, "doc_02_multiline_stagger_highlight", target, i)...)
	}
	if len(markers) != 3 {
		t.Fatalf("markers=%d, want 3", len(markers))
	}
	for i, target := range targets {
		line := target.value
		wantWidth := documentaryGlyphAdvance(line, text.Style.Font, text.Style.FontSize) + float64(len([]rune(line)))*text.Style.Tracking + text.Style.FontSize*0.20
		if got := markers[i].Size[0]; math.Abs(got-wantWidth) > 0.01 {
			t.Errorf("marker %d width=%.2f, want glyph-measured width %.2f", i, got, wantWidth)
		}
	}
	for i := 1; i < len(markers); i++ {
		prevY := markers[i-1].Position[1] + markers[i-1].Size[1]/2
		curY := markers[i].Position[1] + markers[i].Size[1]/2
		if got, want := curY-prevY, text.Style.FontSize*textLineSpacingFactor; math.Abs(got-want) > 0.01 {
			t.Errorf("line %d marker pitch=%.2f, want %.2f", i, got, want)
		}
	}
}

func TestDocumentaryPhraseMotionPreservesCallerFill(t *testing.T) {
	const raw = `{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"caller-fill","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"background":{"kind":"color","color":[0.96,0.95,0.92,1]},"items":[{"id":"phrase","kind":"text_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","motion_id":"doc_14_dual_highlight_sequence","text":"Fatti e interpretazioni devono restare distinti.","start_ms":0,"end_ms":5000,"style":{"fill":"#FFFFFF"}}]}`
	result, err := CompileSemantic([]byte(raw))
	if err != nil {
		t.Fatalf("compile caller fill: %v", err)
	}
	for _, layer := range result.Plan.Layers {
		if layer.ID == "phrase" && layer.Type == "text" {
			if layer.Style == nil || layer.Style.Fill != "#FFFFFF" {
				t.Fatalf("documentary motion overwrote caller fill: %+v", layer.Style)
			}
			return
		}
	}
	t.Fatal("compiled plan has no phrase text layer")
}

func TestDocumentaryMixedFontFallbackKeepsThePhraseReadable(t *testing.T) {
	const phraseText = "Questa frase non contiene le parole chiave previste dal motion"
	raw := []byte(fmt.Sprintf(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"mixed-font-fallback","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"background":{"kind":"color","color":[1,1,1,1]},"items":[{"id":"phrase","kind":"important_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","motion_id":"doc_08_mixed_font_emphasis","text":%q,"start_ms":0,"end_ms":5000}]}`, phraseText))
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile mixed-font fallback: %v", err)
	}
	for _, layer := range result.Plan.Layers {
		if strings.HasPrefix(layer.ID, "phrase-mixed-font-") && layer.Style != nil && strings.Contains(layer.Style.Font, "Inter-Bold.ttf") {
			t.Fatalf("fallback duplicated the whole phrase in the alternate font layer: %s", layer.ID)
		}
	}
	wire, err := result.Plan.Marshal()
	if err != nil {
		t.Fatalf("marshal fallback plan: %v", err)
	}
	var document struct {
		Layers []struct {
			ID    string `json:"id"`
			Spans []struct {
				Style map[string]any `json:"style"`
			} `json:"spans"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(wire, &document); err != nil {
		t.Fatalf("decode fallback wire plan: %v", err)
	}
	for _, layer := range document.Layers {
		if layer.ID != "phrase" {
			continue
		}
		for _, span := range layer.Spans {
			if span.Style["font"] != nil {
				t.Fatal("fallback restyled the whole phrase with the mixed-font family")
			}
			if color, _ := span.Style["color"].(string); strings.EqualFold(color, "#FFFFFF") {
				t.Fatal("fallback erased the base phrase span with the white background color")
			}
		}
	}
}

func TestCatalogPhraseHighlightAliasesLowerTheirDocumentaryRecipes(t *testing.T) {
	for alias, canonical := range documentaryPhraseAliases {
		t.Run(alias, func(t *testing.T) {
			phrase := "La decisione richiede fatti e interpretazioni, e nessuna responsabilita va presunta."
			raw := []byte(fmt.Sprintf(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"alias-%[1]s","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"background":{"kind":"color","color":[1,1,1,1]},"items":[{"id":"phrase","kind":"important_phrase","template_id":"IMPORTANT_PHRASE","preset_id":"phrase_default","motion_id":%[2]q,"text":%[3]q,"start_ms":0,"end_ms":5000}]}`, alias, alias, phrase))
			result, err := CompileSemantic(raw)
			if err != nil {
				t.Fatalf("compile catalog alias: %v", err)
			}
			var phraseLayer *Layer
			markers := 0
			for i := range result.Plan.Layers {
				layer := &result.Plan.Layers[i]
				if layer.ID == "phrase" && layer.Type == "text" {
					phraseLayer = layer
				}
				if strings.HasPrefix(layer.ID, "phrase-marker-") {
					markers++
				}
			}
			if phraseLayer == nil || len(phraseLayer.TextSpans) == 0 || markers == 0 {
				t.Fatalf("%s -> %s did not produce semantic emphasis and marker: phrase=%+v markers=%d", alias, canonical, phraseLayer, markers)
			}
			if canonical == "doc_06_red_keyword_punch" && phraseLayer.TextSpans[0]["style"] == nil {
				t.Fatalf("%s did not apply the canonical red-punch text style", alias)
			}
		})
	}
}
