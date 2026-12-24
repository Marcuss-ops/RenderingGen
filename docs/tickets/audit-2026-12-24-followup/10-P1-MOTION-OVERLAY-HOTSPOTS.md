# [P1] Decomposizione di 7 hotspot di complessità in `motion` e `overlay`

Stato: DONE

## Evidenza fattuale

Baseline `renderinggen/quality-baseline.txt` prima dell'intervento (311 righe):

- `internal/motion/validate_image_group_v1.go` `validateImageGroupV1` — cc **43**, cognitive **35**
- `internal/motion/validate_image_premium_v1.go` `validatePremiumComponentShape` — cc **42**, cognitive **33**
- `internal/motion/validate_image_premium_v1.go` `validatePremiumComponentMotion` — cc **39**, cognitive **45**
- `internal/overlay/editoriallayers/map_callout.go` `(*Plan).ResolveMapCalloutGeometry` — cc **40**, cognitive **28**
- `internal/overlay/shape_resolve_stages.go` `applyShapeProceduralParams` — cc **39**, cognitive **46**
- `internal/overlay/semantic_frame.go` `applyFrameTreatment` — cc **36**, cognitive **39**
- `internal/overlay/image_backdrop.go` `parseImageBackdrop` — cc **34**, cognitive **35**

Tutte funzioni monolitiche con decine di rami, prive di test unitari sui singoli
contratti.

## Soluzione applicata

1. `validateImageGroupV1` scomposta in `validateImageGroupMetadata` (con
   `imageGroupTargetsValid`, `imageGroupBaseMetadataValid`,
   `imageGroupDurationMetadataValid`), `validateImageGroupRequiredProperties`,
   `validateImageGroupMemberTracks` + `validateImageGroupKeyframe`.
2. `validatePremiumComponentShape` scomposta in `validatePremiumComponentType`,
   `validatePremiumComponentPlacement`, `validatePremiumComponentGeometry`
   (`validatePremiumSizeScale`, `validatePremiumPositionOffset`) e
   `validatePremiumComponentTransformRules` (`validatePremiumSyncTransform`,
   `validatePremiumCanvasRules`, `validatePremiumShapePathRules`).
3. `validatePremiumComponentMotion` scomposta in
   `validatePremiumEffectParamTracks` (+ `validatePremiumEffectParamSamples`),
   `validatePremiumTrim` (+ `validatePremiumTrimKeyframes`,
   `premiumTrimKeyframeValid`) e `validatePremiumEffects`.
4. `ResolveMapCalloutGeometry` scomposta in `validateCalloutAdmission`
   (+ `calloutDeclared`), `validateCalloutCanvas`,
   `calloutProjectionBounds` (+ `validCalloutProjection`), `selectCalloutSlot`,
   `buildCalloutLeaders`.
5. `applyShapeProceduralParams` scomposta in `applyShapePoints`,
   `applyShapeOptionalNumbers`, `applyShapeRadius`, `applyShapeCornerRadius`,
   `applyShapeDeviceFrame`.
6. `applyFrameTreatment` scomposta in `validateFrameDeclaration`
   (+ `frameHasAnyTreatment`, `validateFrameStrokeDeclaration`),
   `applyFrameBorder` (+ `validateFrameBorder`), `applyFrameStroke`,
   `applyFrameShadows`.
7. `parseImageBackdrop` scomposta in `resolveImageBackdropParams`,
   `validateBackdropProperties`, `parseBackdropNumbers` (`parseBackdropZoom`,
   `parseBackdropBlur`), `parseBackdropAsset`, `parseBackdropGridOption`.
8. Test di parità aggiunti in:
   - `internal/motion/audit_hotspot_extraction2_test.go`
   - `internal/overlay/audit_hotspot_extraction2_test.go`
   - `internal/overlay/editoriallayers/audit_callout_extraction_test.go`
9. Baseline complessità aggiornata deliberatamente **311 → 304** (sotto la
   soglia-obiettivo di 305).

## Test e verifica

- `go test ./internal/motion/ ./internal/overlay/ ./internal/overlay/editoriallayers/`
- `go test ./internal/architecture/`
- `RENDERINGGEN_SKIP_GPU_E2E=1 go test ./...`
- `go test ./...` in `queue` e `objectstore`
- `go vet ./...`, `gofmt -l` puliti
- `python3 ../scripts/complexity_gate.py` — **PASS**, baseline 304

## Criterio di chiusura

Le sette funzioni originarie non compaiono più nella baseline; nessuna nuova
violazione; baseline ridotta a **304** (< 305); tutti i test e i gate verdi.
