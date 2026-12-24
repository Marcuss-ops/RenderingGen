# [P0] Complexity gate FAIL su HEAD: ValidateSubtitleBurn + prepareSubtitles

Stato: DONE
Priorità: P0
SHA auditato: `eb6fc07`
Evidenza: `cd renderinggen && python3 ../scripts/complexity_gate.py`

## Evidenza e impatto

Il gate di complessità (eseguito in CI `.github/workflows/build.yaml` prima di
build/release) fallisce con 4 finding:

```
NEW    internal/overlay/subtitle_frame_gate.go ValidateSubtitleBurn cc=37 cognitive=59
WORSE  internal/processor/prepare_stages.go (*Processor).prepareSubtitles cc 20 -> 21
WORSE  internal/processor/prepare_stages.go (*Processor).prepareSubtitles cognitive 21 -> 22
```

`ValidateSubtitleBurn` è una funzione nuova che non è mai entrata nella baseline:
blocca il job `python3 ../scripts/complexity_gate.py` e quindi la release.
`prepareSubtitles` è peggiorata; il gate fallisce anche su un baselined che cresce.
Nessuno dei due è un bug funzionale: è debito di leggibilità che impedisce il
merge. Va **ridotto** il codice, non aggiornata la baseline.

## Procedura

### 1. Decomporre `ValidateSubtitleBurn`

File: `renderinggen/internal/overlay/subtitle_frame_gate.go` (funzione righe 43-155).

La funzione oggi fa cinque cose in un unico blocco: valida il box, risolve il font,
itera i layer, valida ogni riga (misura + glyph coverage), ordina e verifica i
cue. Estrarre quattro helper e mantenere la firma pubblica invariata.

```go
// nuovo tipo a livello di package, prima di ValidateSubtitleBurn
type subtitleCueWindow struct {
	id    string
	start int64
	end   int64
}

// ValidateSubtitleBurn ... (firma e doc invariati)
func ValidateSubtitleBurn(plan *Plan, box SubtitleStyleBox, fontFile string) (SubtitleBurnReport, error) {
	var report SubtitleBurnReport
	if err := validateSubtitleBox(plan, box); err != nil {
		return report, err
	}
	parsed, err := gateFont(fontFile)
	if err != nil {
		return report, err
	}
	cues, err := collectSubtitleCueWindows(plan, box, fontFile, parsed, &report)
	if err != nil {
		return report, err
	}
	if report.CueCount == 0 {
		return report, fmt.Errorf("subtitle gate: burn requested but no subtitle cue layer was lowered")
	}
	if err := validateSubtitleCueWindows(cues); err != nil {
		return report, err
	}
	report.BoxW = float64(box.Width)
	return report, nil
}

func validateSubtitleBox(plan *Plan, box SubtitleStyleBox) error {
	if plan == nil {
		return fmt.Errorf("subtitle gate: plan is required")
	}
	if box.Width <= 0 || box.Height <= 0 {
		return fmt.Errorf("subtitle gate: subtitle box must have positive size")
	}
	if box.X < 0 || box.Y < 0 || box.X+box.Width > plan.Canvas.Width || box.Y+box.Height > plan.Canvas.Height {
		return fmt.Errorf("subtitle gate: box x=%d y=%d w=%d h=%d escapes canvas %dx%d",
			box.X, box.Y, box.Width, box.Height, plan.Canvas.Width, plan.Canvas.Height)
	}
	if box.Y < plan.Canvas.Height/2 {
		return fmt.Errorf("subtitle gate: subtitle box y=%d is not anchored in the bottom band of the %dpx canvas",
			box.Y, plan.Canvas.Height)
	}
	return nil
}

func collectSubtitleCueWindows(plan *Plan, box SubtitleStyleBox, fontFile string, parsed *sfnt.Font, report *SubtitleBurnReport) ([]subtitleCueWindow, error) {
	var cues []subtitleCueWindow
	for _, layer := range plan.Layers {
		if !strings.HasPrefix(layer.ID, "subtitle_cue_") {
			continue
		}
		win, err := validateSubtitleCueLayer(layer, plan.Canvas, box, parsed, report)
		if err != nil {
			return nil, err
		}
		cues = append(cues, win)
		report.CueCount++
		if report.FirstFrame == 0 || win.start < report.FirstFrame {
			report.FirstFrame = win.start
		}
		if win.end > report.LastEndFrame {
			report.LastEndFrame = win.end
		}
	}
	return cues, nil
}

func validateSubtitleCueLayer(layer Layer, canvas Canvas, box SubtitleStyleBox, parsed *sfnt.Font, report *SubtitleBurnReport) (subtitleCueWindow, error) {
	if layer.Type != "text" {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s has type %q, want text", layer.ID, layer.Type)
	}
	text := strings.TrimSpace(layer.Text)
	if text == "" {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s carries empty text", layer.ID)
	}
	lines := strings.Split(text, "\n")
	if len(lines) > MaxSubtitleLines {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s renders %d lines (max %d): %q",
			layer.ID, len(lines), MaxSubtitleLines, text)
	}
	if len(lines) > report.MaxLines {
		report.MaxLines = len(lines)
	}
	fontSize := 0.0
	if layer.Style != nil {
		fontSize = layer.Style.FontSize
	}
	if fontSize <= 0 {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s has no font size", layer.ID)
	}
	needed := math.Ceil(float64(len(lines)) * fontSize * subtitleLineHeightFactor)
	if needed > float64(box.Height)+1 {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s needs %.0fpx height, box is %dpx", layer.ID, needed, box.Height)
	}
	for _, line := range lines {
		if err := validateSubtitleLine(layer.ID, line, box.Width, parsed, fontSize, report); err != nil {
			return subtitleCueWindow{}, err
		}
	}
	if layer.DurationFrames <= 0 {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s has non-positive duration", layer.ID)
	}
	start := layer.StartFrame
	end := start + layer.DurationFrames
	if canvas.DurationFrames > 0 && end > canvas.DurationFrames {
		return subtitleCueWindow{}, fmt.Errorf("subtitle gate: %s window %d..%d exceeds clip frames %d",
			layer.ID, start, end, canvas.DurationFrames)
	}
	return subtitleCueWindow{id: layer.ID, start: start, end: end}, nil
}

func validateSubtitleLine(layerID, line string, boxWidth float64, parsed *sfnt.Font, fontSize float64, report *SubtitleBurnReport) error {
	if strings.TrimSpace(line) == "" {
		return fmt.Errorf("subtitle gate: %s has an empty line", layerID)
	}
	width, err := measureSubtitleLineWidth(parsed, line, fontSize)
	if err != nil {
		return fmt.Errorf("subtitle gate: %s line %q: %w", layerID, line, err)
	}
	if width > report.MaxLineW {
		report.MaxLineW = width
	}
	if width > boxWidth+0.5 {
		return fmt.Errorf("subtitle gate: %s line %q measures %.1fpx, box is %dpx", layerID, line, width, boxWidth)
	}
	if err := gateGlyphCoverage(parsed, line); err != nil {
		return fmt.Errorf("subtitle gate: %s line %q: %w", layerID, line, err)
	}
	return nil
}

// measureSubtitleLineWidth è la versione "parsed" di measuredLineWidthErr:
// non richiama gateFont per ogni riga (che riacquisisce il lock della cache).
func measureSubtitleLineWidth(parsed *sfnt.Font, line string, fontSize float64) (float64, error) {
	if line == "" || fontSize <= 0 {
		return 0, fmt.Errorf("invalid line/size")
	}
	ppem := fixed.Int26_6(math.Round(fontSize * 64))
	var buf sfnt.Buffer
	var total fixed.Int26_6
	for _, r := range line {
		index, err := parsed.GlyphIndex(&buf, r)
		if err != nil || index == 0 {
			return 0, fmt.Errorf("missing glyph for %q", string(r))
		}
		advance, err := parsed.GlyphAdvance(&buf, index, ppem, font.HintingNone)
		if err != nil {
			return 0, err
		}
		total += advance
	}
	return float64(total) / 64, nil
}

// validateSubtitleCueWindows sostituisce l'insertion sort manuale con sort.Slice
// e mantiene l'identico errore di overlap.
func validateSubtitleCueWindows(cues []subtitleCueWindow) error {
	sort.Slice(cues, func(i, j int) bool { return cues[i].start < cues[j].start })
	for i := 1; i < len(cues); i++ {
		if cues[i].start < cues[i-1].end {
			return fmt.Errorf("subtitle gate: cues %s and %s overlap at frame %d",
				cues[i-1].id, cues[i].id, cues[i].start)
		}
	}
	return nil
}
```

Aggiungere `"sort"` agli import e rimuovere `measuredLineWidthErr` se non ha
altri chiamanti (`grep -n measuredLineWidthErr renderinggen/internal/`): oggi
è usata solo qui. Il comportamento resta identico (stessi errori, stesso ordine,
stesso fail-closed).

Verifica intermedia:
```bash
cd renderinggen
go test ./internal/overlay/ -run 'Subtitle' -count=1
go run github.com/fzipp/gocyclo@v0.6.0 -over 10 ./internal/overlay/subtitle_frame_gate.go
```

### 2. Decomporre `prepareSubtitles`

File: `renderinggen/internal/processor/prepare_stages.go` (righe 390-455).

Estrarre la risoluzione degli asset (`subtitlePath`, `fontPath`) e il burn+gate
in due helper; `prepareSubtitles` resta orchestrazione e metriche.

```go
// risolve i due asset materializzati scandendo st.assets una volta sola
func resolveSubtitleAssetPaths(assets []queue.AssetRef, sub overlay.SubtitleRef) (subtitlePath, fontPath string, err error) {
	for _, asset := range assets {
		if strings.EqualFold(asset.Hash, sub.Hash) {
			subtitlePath = asset.LogicalPath
		}
		ext := strings.ToLower(filepath.Ext(asset.LogicalPath))
		if ext != ".ttf" && ext != ".otf" {
			continue
		}
		if sub.FontHash != "" && strings.EqualFold(asset.Hash, sub.FontHash) {
			fontPath = asset.LogicalPath
		} else if sub.FontHash == "" && fontPath == "" {
			fontPath = asset.LogicalPath
		}
	}
	if subtitlePath == "" {
		return "", "", fmt.Errorf("processor: burn subtitles asset %s was not materialized", sub.Hash)
	}
	if fontPath == "" {
		return "", "", fmt.Errorf("processor: burn subtitles requires a materialized .ttf or .otf font")
	}
	return subtitlePath, fontPath, nil
}

type subtitleBurnResult struct {
	cues  int
	gate  overlay.SubtitleBurnReport
	start time.Time
}
```

Poi in `prepareSubtitles`:
```go
func (p *Processor) prepareSubtitles(st *prepareState) error {
	if !st.compiledSemantic || !st.result.Subtitle.Present || !st.result.Subtitle.Burn {
		return nil
	}
	sub := st.result.Subtitle
	relSubtitlePath, fontPath, err := resolveSubtitleAssetPaths(st.assets, sub)
	if err != nil {
		return err
	}
	burn, err := p.burnLoweredSubtitles(st, relSubtitlePath, fontPath)
	if err != nil {
		return err
	}
	st.packageStale = true
	st.record(metricnames.PrepareBurnStem, burn.start)
	st.metrics[metricnames.SubtitleBurnUS] = float64(time.Since(burn.start).Microseconds())
	st.metrics[metricnames.SubtitleBurnMS] = st.metrics[metricnames.SubtitleBurnUS] / 1000
	st.metrics[metricnames.SubtitleLayers] = float64(burn.cues)
	workerlog.ByJobID(st.job.ID).Infof("lowered %d ASS cues into Chronon GPU text layers (gate: cues=%d max_lines=%d max_width=%.1f/%.0fpx)",
		burn.cues, burn.gate.CueCount, burn.gate.MaxLines, burn.gate.MaxLineW, burn.gate.BoxW)
	return nil
}

func (p *Processor) burnLoweredSubtitles(st *prepareState, relSubtitlePath, fontPath string) (subtitleBurnResult, error) {
	burnStart := time.Now()
	subtitleBytes, err := os.ReadFile(filepath.Join(st.ws.Root(), relSubtitlePath))
	if err != nil {
		return subtitleBurnResult{}, fmt.Errorf("processor: read subtitles %s: %w", filepath.Join(st.ws.Root(), relSubtitlePath), err)
	}
	burnStyle, burnBox, err := st.result.ResolveSubtitleStyle()
	if err != nil {
		return subtitleBurnResult{}, err
	}
	if burnStyle == nil || burnBox.Width <= 0 || burnBox.Height <= 0 {
		return subtitleBurnResult{}, fmt.Errorf("processor: burn subtitles requires a typed subtitle style block (font_size_px, width/height) in the plan")
	}
	burnBox.FontFile = filepath.Join(st.ws.Root(), filepath.FromSlash(fontPath))
	cues, err := overlay.BurnASSIntoPlanTyped(st.plan, subtitleBytes, fontPath, burnStyle, burnBox)
	if err != nil {
		return subtitleBurnResult{}, err
	}
	report, err := overlay.ValidateSubtitleBurn(st.plan, burnBox, burnBox.FontFile)
	if err != nil {
		return subtitleBurnResult{}, fmt.Errorf("processor: subtitle frame gate: %w", err)
	}
	return subtitleBurnResult{cues: cues, gate: report, start: burnStart}, nil
}
```

Nota: nel codice originale `subtitlePath` era già assoluto
(`filepath.Join(st.ws.Root(), asset.LogicalPath)`); l'helper restituisce il
`LogicalPath` e la join viene fatta nel reader — un solo punto invece di due.
Se si preferisce non cambiare semantiche intermedie, lasciare la join
nell'helper e non rifarla nel reader.

### 3. Ratchet della baseline

Solo dopo che il gate è verde:
```bash
cd renderinggen
python3 ../scripts/complexity_gate.py      # deve dire PASS
make complexity-baseline                  # rimuove le righe migliorate
python3 ../scripts/complexity_gate.py      # PASS definitivo
```
Non aggiungere righe in `quality-baseline.txt` e non usare
`quality-exceptions.tsv`: qui il debito si riduce, non si congela.

### 4. Test di regressione

- `renderinggen/internal/overlay/subtitle_frame_gate_test.go` (se manca): casi
  box fuori canvas/bottom band, 3 righe, riga vuota, font mancante, carattere
  senza glyph, cue sovrapposti, cue senza layer. I test attuali sul gate (cercare
  `ValidateSubtitleBurn` nei test esistenti) devono continuare a passare senza
  modifiche.
- `renderinggen/internal/processor/prepare_stages` test: il flusso burn+gate
  resta coperto da `prepare_contract_test.go`/`prepare_selfheal_test.go`; verificare
  con `go test ./internal/processor/ -count=1`.

## Definition of done

- [ ] `ValidateSubtitleBurn` < CC 15 e cognitive < 20; `prepareSubtitles` torna
      sotto i valori baseline precedenti (cc<=20, cognitive<=21).
- [ ] `validateSubtitleBox` / `validateSubtitleLine` / `validateSubtitleCueLayer`
      / `validateSubtitleCueWindows` estratti e testati indirettamente dalla suite existing.
- [ ] `python3 ../scripts/complexity_gate.py` PASS con baseline ridotta (320 → 318/319 righe).
- [ ] `go test ./internal/overlay/ ./internal/processor/ -count=1` verde.
- [ ] `gofmt -l cmd internal` vuoto.

## Rollback

Revert del commit: le funzioni hanno la stessa firma pubblica e lo stesso
comportamento fail-closed, quindi il rollback non lascia stato persistente.
