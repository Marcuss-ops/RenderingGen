// text_metrics.go owns the real glyph metrics used to size a caption plate.
//
// estimatedTextWidth is a layout heuristic: it keeps wrapping and fitting
// independent from any font file, but it is deliberately font-agnostic, so on a
// bold display face it underestimates the rendered advance by ~8-10%. Sizing a
// plate from it (and compensating with a fixed padding) is what made a
// one-phrase cue carry the same 150px gutters as a full two-line caption.
//
// Burned subtitles are lowered after their font has been materialized, so the
// exact advance is available: measure the line with the real TTF/OTF and the
// plate can follow the text instead of a guessed width.
package overlay

import (
	"math"
	"os"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// subtitlePlateFallbackWidthSafety widens the font-agnostic estimate. The
// rune table is deliberately conservative for layout, but for a plate it
// underestimates a bold display face by ~8-10%: without this factor a cue
// whose font could not be measured ends up with its last glyphs a few pixels
// from the plate edge. The exact path is not scaled.
const subtitlePlateFallbackWidthSafety = 1.1

// captionFontMetrics memoizes parsed fonts. A burn measures one line per cue;
// re-parsing the same TTF for every plate would cost more than the pass itself.
// A nil entry is a failed parse and is cached too: the same missing/corrupt
// font must not be re-read once per cue.
// captionFontCacheLimit bounds the number of parsed fonts kept for the life of
// the process: the real bundle has a handful of fonts, and a per-job font path
// must not grow the cache without bound.
const captionFontCacheLimit = 64

var captionFontMetrics = struct {
	mu    sync.Mutex
	fonts map[string]*sfnt.Font
}{fonts: make(map[string]*sfnt.Font)}

// captionLineWidth returns the advance width of one caption line in pixels.
// It uses the real font when fontFile is readable and parses as sfnt, and falls
// back to the font-agnostic estimate otherwise (tests without a font, or a plan
// whose bundled font is staged later in the same pass).
func captionLineWidth(line, fontFile string, fontSize float64) float64 {
	if width, ok := measuredLineWidth(line, fontFile, fontSize); ok {
		return width
	}
	return estimatedTextWidth(line, fontSize) * subtitlePlateFallbackWidthSafety
}

// measuredLineWidth sums the horizontal advances of the rendered runes at
// fontSize. Kerning is deliberately not applied: the Chronon text rasterizer
// lays glyphs out by advance too, and a plate sized from an unhinted advance
// keeps a hair of extra room on the sides.
func measuredLineWidth(line, fontFile string, fontSize float64) (float64, bool) {
	if line == "" || fontFile == "" || fontSize <= 0 {
		return 0, false
	}
	parsed := captionFont(fontFile)
	if parsed == nil {
		return 0, false
	}
	ppem := fixed.Int26_6(math.Round(fontSize * 64))
	var buf sfnt.Buffer
	var total fixed.Int26_6
	for _, r := range line {
		index, err := parsed.GlyphIndex(&buf, r)
		if err != nil {
			return 0, false
		}
		advance, err := parsed.GlyphAdvance(&buf, index, ppem, font.HintingNone)
		if err != nil {
			return 0, false
		}
		total += advance
	}
	return float64(total) / 64, true
}

func captionFont(path string) *sfnt.Font {
	captionFontMetrics.mu.Lock()
	if cached, ok := captionFontMetrics.fonts[path]; ok {
		captionFontMetrics.mu.Unlock()
		return cached
	}
	captionFontMetrics.mu.Unlock()

	// I/O + parse fuori dal lock: due goroutine sullo stesso path possono
	// caricarlo in parallelo, ma solo il primo inserimento vince.
	parsed := loadCaptionFont(path)

	captionFontMetrics.mu.Lock()
	defer captionFontMetrics.mu.Unlock()
	if cached, ok := captionFontMetrics.fonts[path]; ok {
		return cached
	}
	if len(captionFontMetrics.fonts) >= captionFontCacheLimit {
		for key := range captionFontMetrics.fonts {
			delete(captionFontMetrics.fonts, key)
			break
		}
	}
	captionFontMetrics.fonts[path] = parsed
	return parsed
}

func loadCaptionFont(path string) *sfnt.Font {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	parsed, err := sfnt.Parse(data)
	if err != nil {
		return nil
	}
	return parsed
}
