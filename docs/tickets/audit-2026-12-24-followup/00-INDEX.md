# Audit strutturale follow-up — RenderingGen (2026-12-24)

Secondo passaggio dell'audit `audit-2026-12-24`, eseguito sul working tree
corrente (`main` @ `eb6fc07` + fix non ancora committati del primo audit).
Metodo: criteri del framework (SSOT/DRY, primitive obsession, duplicazione
semantica, complessità, I/O, dead code) verificati sul codice reale, non su
supposizioni.

Verifiche eseguite in questa sessione:
- `go build ./...` su `renderinggen`: **OK**
- `go test ./internal/architecture/`: **PASS** (20.4s)
- `python3 ../scripts/complexity_gate.py`: **PASS** (318 funzioni, baseline 318)
- `go run ../tools/archaudit/main.go -dir internal/overlay`: overlay = 103 file
  di produzione, 63.404 righe, 1953 funzioni top-level
- `go run ../tools/archaudit/main.go -dir internal/processor`: 48 file di
  produzione, 24.730 righe

## Problemi trovati e ticket aperti

- [x] [P1] [01 — Microsecond-window validation duplicata in 5 file (SSOT/primitive obsession)](01-P1-TIME-WINDOW-SSOT.md)
- [x] [P1] [02 — `editoriallayers.Window` non valida l'overflow e `EndUS()` può andare in wrap-around](02-P1-EDITORIALLAYERS-WINDOW-OVERFLOW.md)
- [x] [P2] [03 — Helper numerici/stringa duplicati con bug di precisione (`minInt64` via float64)](03-P2-NUMERIC-HOSKELETON-DUPLICATION.md)
- [x] [P0] [04 — Fix dell'audit precedente non committati e file nuovi untracked](04-P0-UNCOMMITTED-AUDIT-FIXES.md)
- [x] [P1] [05 — Overflow int64 nella proiezione µs delle finestre legacy in millisecondi](05-P1-LEGACY-MS-WINDOW-OVERFLOW.md)
- [x] [P2] [06 — `slugify` duplicata nei due comandi demo mappa](06-P2-CLI-SLUGIFY-SSOT.md)
- [x] [P3] [07 — Wrapper locali residui di membership su `[]string`](07-P3-STRING-MEMBERSHIP-WRAPPERS.md)
- [x] [P1] [08 — Decomposizione di 4 hotspot di complessità in `internal/overlay`](08-P1-OVERLAY-HOTSPOT-DECOMPOSITION.md)
- [x] [P1] [09 — Decomposizione hotspot di complessità in `schemaval` e `motion`](09-P1-SCHEMAVAL-MOTION-HOTSPOTS.md)
- [x] [P1] [10 — Decomposizione di 7 hotspot di complessità in `motion` e `overlay`](10-P1-MOTION-OVERLAY-HOTSPOTS.md)

## Esito atteso

Ogni ticket contiene: evidenza fattuale (file:riga), impatto, soluzione
strutturale completa file per file, test da aggiungere e comando di verifica.
