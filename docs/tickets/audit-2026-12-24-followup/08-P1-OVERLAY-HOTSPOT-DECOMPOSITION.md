# [P1] Decomposizione di 4 hotspot di complessità in `internal/overlay`

Stato: DONE

## Evidenza fattuale

Baseline `renderinggen/quality-baseline.txt` (prima dell'intervento):

- `internal/overlay/semantic_map.go` `validateMapLODs` — cc **42**, cognitive **40**
- `internal/overlay/semantic_map.go` `validateMapPresentationParams` — cc **37**, cognitive **49**
- `internal/overlay/shape_params.go` `applyChartParams` — cc **31**, cognitive **53**
- `internal/overlay/runtime_style.go` `validateTextRuntimeOverrides` — cc **27**, cognitive **47**

Tutte e quattro erano funzioni lineari molto lunghe, difficili da modificare
senza regressioni e non coperte da test unitari diretti sui singoli rami.

## Soluzione applicata

1. `validateMapLODs` estratta in:
   - `validateStaticMapBasemap` (ramo statico);
   - `validateMapCameraEndpoints` / `validateMapCameraScalars`;
   - `validateMapLODEntry`, a sua volta divisa in `validateMapLODGeometry`,
     `validateMapLODAsset` e `validateMapLODPins`.
   Codice e messaggi d'errore preservati; nuovo file
   `semantic_map_presentation_params.go` per tenere `semantic_map.go` sotto il
   limite di 800 righe.
2. `validateMapPresentationParams` estratta in:
   - `validateMapPlaceParam`;
   - `validateCertifiedMapKeys`;
   - `validateMapFxParam`;
   - `validateMapPinTimingParam` + `validateMapPinTimingEntry`;
   - `validateMapGroupParam`.
   Ordine di validazione invariato.
3. `applyChartParams` estratta in:
   - `validateChartKeys`;
   - `resolveChartType` + `validChartType`;
   - `parseChartData`;
   - `parseChartColors`.
4. `validateTextRuntimeOverrides` estratta in:
   - `rejectUnsupportedTextRuntimeKeys`;
   - `validateMediaTextRuntimeOverrides` + `validateMediaTextRuntimeKey`;
   - `validateMapTextRuntimeOverrides`;
   - `validatePlainTextRuntimeOverrides`.
5. Nuovo test di parità `internal/overlay/audit_hotspot_extraction_test.go`
   su: overflow timing legacy, chart (campi invalidi/validi), runtime style
   (cursor/shape/map/preset), presentazione mappa (place/catalogo/group),
   LOD static/camera.

## Test e verifica

- `go test ./internal/overlay/`
- `go test ./internal/architecture/`
- `RENDERINGGEN_SKIP_GPU_E2E=1 go test ./...`
- `go test ./...` in `queue` e `objectstore`
- `go vet ./...`
- `python3 ../scripts/complexity_gate.py` — PASS, baseline **317 → 315**
  (tutte e 4 le funzioni originali non superano più le soglie; nessuna nuova
  violazione).

## Criterio di chiusura

Le quattro funzioni non compaiono più nella baseline di complessità; la
baseline scende da 317 a 315 righe; tutti i test e i gate architetturali
passano.
