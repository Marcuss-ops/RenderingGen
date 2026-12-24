# [P1] Decomposizione hotspot di complessità in `schemaval` e `motion`

Stato: DONE

## Evidenza fattuale

Baseline `renderinggen/quality-baseline.txt` prima dell'intervento:

- `internal/schemaval/schemaval.go` `validateSchemaKeywords` — cc **35**, cognitive **73**
- `internal/motion/presentation_catalog.go` `validateEntityPresentationCatalog` — cc **43**, cognitive **60**
- `internal/motion/types.go` `validateVisualAccentsV1Family` — cc **45**, cognitive **53**
- `internal/motion/validate_image_motion.go` `validateImageMotionTrack` — cc **33**, cognitive **55**

Le quattro funzioni concentravano decine di rami di validazione in un unico
blocco, rendendo difficile isolare i singoli contratti e aggiungere test mirati.

## Soluzione applicata

1. **`validateSchemaKeywords`** scomposta in:
   - `validateRefKeyword`, `validateConstKeyword`, `validateEnumKeyword`;
   - `validateBooleanCombinators` + `validateAllOf`, `validateAnyOf`,
     `validateOneOf`, `validateNotKeyword`;
   - `validateConditionalKeywords`.
   Estratte in `internal/schemaval/keyword_validation.go` per non far crescere
   `schemaval.go` oltre il ratchet di dimensione.
2. **`validateEntityPresentationCatalog`** scomposta in:
   - `validatePresentationFamily` + `validatePresentationFamilyMetadata`;
   - `validatePresentationPreset`, `validatePresentationPresetMetadata`,
     `validatePresentationPresetTracks`, `validatePresentationPresetKeyframes`;
   - `requireAllPresentationFamilies`.
   Ordine dei controlli e messaggi d'errore invariati.
3. **`validateVisualAccentsV1Family`** scomposta in:
   - `validateVisualAccentsShape` + `validateVisualAccentsCameraFlags`;
   - `validateVisualAccentsRecipe` con `validatePaintRecipe`,
     `validateBrushRecipe`, `validateWebRectRecipe`, `validateLightLeakRecipe`.
   Estratte in `internal/motion/visual_accents_validation.go` per rispettare il
   file-size ratchet.
4. **`validateImageMotionTrack`** scomposta in:
   - `imageTrackPropertyAllowed`;
   - `validateImageTrackKeyframe` + `validateImageVectorShape`,
     `validateImageColorVector`, `validateImageTrimVector`.
5. Test di parità aggiunti:
   - `internal/schemaval/audit_keyword_extraction_test.go`;
   - `internal/motion/audit_hotspot_extraction_test.go`.
6. Baseline complessità aggiornata deliberatamente **315 → 311**; baseline
   dimensione file aggiornata (rimossa `schemaval.go`, ridotta `types.go`).

## Test e verifica

- `go test ./internal/schemaval/ ./internal/motion/`
- `go test ./internal/architecture/`
- `RENDERINGGEN_SKIP_GPU_E2E=1 go test ./...`
- `go test ./...` in `queue` e `objectstore`
- `go vet ./...` e `gofmt -l` puliti
- `python3 ../scripts/complexity_gate.py` — **PASS**, baseline 311

## Criterio di chiusura

Le quattro funzioni non compaiono più nella baseline di complessità; nessuna
nuova violazione; baseline ridotta a 311; tutti i test e i gate architetturali
verdi.
