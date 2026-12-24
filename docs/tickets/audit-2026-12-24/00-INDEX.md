# Audit 2026-12-24 — RenderingGen

Snapshot: `main` @ `eb6fc07`, working tree pulita.
Metodo: audit strutturale (`fragilità architetturale`, `complessità`, `duplicazione/SSOT`,
`stato globale`, `performance`, `resilienza`, `dead code`) + verifica eseguibile dei gate.

Verifiche eseguite:
- `go build ./...` + `go vet ./...` su `renderinggen`, `queue`, `objectstore`: **OK**
- `gofmt -l` sui tre moduli: **pulito**
- `go test ./internal/architecture/ ./internal/workerlog/`: **PASS** (architecture 30s)
- `python3 ../scripts/complexity_gate.py`: **FAIL** (4 finding)
- Suíte completa `-race`, golden, GPU/Chronon: **non eseguita** (richiede GPU/ambiente)

## Ticket aperti

- [x] [P0] [Complexity gate FAIL su HEAD: ValidateSubtitleBurn + prepareSubtitles](01-P0-COMPLEXITY-GATE.md)
- [x] [P1] [Parent finalizer: lease renewal senza retry né diagnosi](02-P1-PARENT-LEASE-RENEWAL.md)
- [x] [P1] [POST fail-permanent risponde 200 su richiesta invalida](03-P1-FAIL-PERMANENT-SILENT-200.md)
- [x] [P1] [Gate dimensione file copre solo overlay (24 file >500 righe fuori)](04-P1-FILE-SIZE-GATE.md)
- [x] [P1] [Fan-out goroutine non limitato in prescale e finalizer](05-P1-GOROUTINE-FANOUT.md)
- [x] [P2] [Default motion pool duplicati in più tabelle (rischio semantic drift)](06-P2-MOTION-DEFAULT-SSOT.md)
- [x] [P2] [Caption font cache: lock tenuto durante I/O e chiavi non limitate](07-P2-FONT-CACHE-LOCK.md)
- [x] [P2] [Guardie e messaggi duplicati in transition_routes / chain_compile](08-P2-DUPLICATE-GUARDS.md)

## Valutazioni chiuse senza ticket

- **Cicli di import:** 0 per costruzione (vincolo Go) e pinning architetturale presente.
- **Stato globale mutabile:** censito in `docs/operations/global-state-census.md`; solo cataloghi
  immutabili e cache di processo. Nessun seam mutabile per-request.
- **Duplicazione retention** (`tools/media_retention.py` vs `objectstore/internal/store/retention.go`):
  verificata, sono due domini diversi (igiene del repo git vs disco del CAS a runtime), non è una
  violazione SSOT. Nessuna azione.
- **Conformance gate:** baseline ratchet a 3 righe, nessuna violazione storica residua.
- **Dead code / TODO:** CI esegue `deadcode`; nessun TODO/FIXME di sostanza.

## Esito (2026-12-24)

Tutti i ticket sono stati implementati e verificati:
- `complexity_gate.py`: PASS (318 funzioni, baseline 318)
- `go build`, `go vet`, `gofmt` puliti su renderinggen, queue, objectstore
- `go test ./...` verde su renderinggen (RENDERINGGEN_SKIP_GPU_E2E=1), queue, objectstore
- fix extra: `TestMigrationsOrdered` aggiornato per la migration 036 gia presente su HEAD
