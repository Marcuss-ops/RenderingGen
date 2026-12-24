# [P1] Legacy millisecond window can overflow int64 in the microsecond projection

Stato: DONE

## Evidenza fattuale

- `renderinggen/internal/overlay/semantic_helpers.go:121-122`:
  `itemWindowUS` proietta gli item legacy con `item.StartMS * 1000`,
  `item.EndMS * 1000`.
- `renderinggen/internal/overlay/semantic_helpers.go:128-129`:
  `imageLayerWindowUS` fa la stessa moltiplicazione sui layer figli.
- `renderinggen/internal/overlay/semantic_contract_types.go` (ramo legacy di
  `normalizeSemanticItemTiming`) validava solo `duration_ms` e la coerenza con
  `end_ms - start_ms`; nessun limite superiore su `end_ms`.
- `renderinggen/internal/overlay/semantic_compile.go:267` validava solo
  `StartMS < 0 || EndMS <= StartMS`, non l'overflow della proiezione.

Con `end_ms > math.MaxInt64/1000` la moltiplicazione va in wrap-around e
produce una finestra negativa a valle (frame/ritagli errati) invece di un
errore di contratto.

## Soluzione applicata

1. `renderinggen/internal/timewindow/timewindow.go`: aggiunta
   `FromMillis(startMS, endMS int64) (Span, bool)` che rifiuta start negativo,
   intervallo invertito/vuoto e `endMS > math.MaxInt64/1000`.
2. `renderinggen/internal/timewindow/timewindow_test.go`: test
   `TestFromMillis` (valid, zero start, negative, empty, inverted, boundary,
   overflow).
3. `renderinggen/internal/overlay/semantic_contract_types.go`: il ramo legacy
   di `normalizeSemanticItemTiming` ora chiama `normalizeLegacyMillisTiming`,
   che valida la finestra con `timewindow.FromMillis` prima di qualsiasi
   proiezione; la differenza `end_ms-start_ms` viene calcolata solo su estremi
   non negativi e ordinati.

## Test e verifica

- `go test ./internal/timewindow/`
- `go test ./internal/overlay/`
- `go test ./internal/architecture/`
- `python3 ../scripts/complexity_gate.py`

## Criterio di chiusura

Un item legacy `start_ms=0, end_ms=MaxInt64/1000+1` viene rifiutato con errore
di validazione; nessuna moltiplicazione ms→µs può più andare in wrap-around.
