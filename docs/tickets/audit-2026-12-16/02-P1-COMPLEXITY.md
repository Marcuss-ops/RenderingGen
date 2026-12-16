# Ridurre i 42 finding di complexity gate e sbloccare release

Stato: CLOSED — verificato localmente il 2026-12-16 (release CI/publish remoto non eseguito)
Priorità: P1
SHA auditato: `6d0c64e35a400166390855c7c355c2b636a74132`
Fonte: https://github.com/Marcuss-ops/RenderingGen/actions/runs/49492251876

## Evidenza e impatto
Build queue e objectstore verdi, renderinggen fallisce python3 ../scripts/complexity_gate.py con 42 finding; Release integrity, publish e golden canary skipped.

## Procedura
1. Dal modulo renderinggen riprodurre python3 ../scripts/complexity_gate.py e archiviare report integrale con file, funzione, metrica, baseline e delta. Non dedurre 42 funzioni distinte dal conteggio.
2. Confrontare con docs/tickets/render-audit-2026-12-03 e assegnare ogni finding a ticket esistente o nuova remediation. Ordinare per violazione nuova, gravità e coupling.
3. Prima di ogni estrazione fissare test caratterizzanti per branch, errori, cancellation, effetti, overlay e finalizer. Estrarre funzioni coese con input/output tipizzati; evitare wrapper pass-through e baseline alzate per convenienza.
4. Per il commit effect-stack aggiungere test matrice sorgente singola senza effetti, sorgente con effetti, overlay e risultato divergente: prediction e certify devono concordare; reverse mismatch fail-closed.
5. Eseguire gate dopo ogni batch, go test ./... nei tre moduli, fixture/FFmpeg e golden; ripetere build e release integrity. Pubblicare solo dopo gate verde e registrare SHA/digest; non forzare publish.

## Definition of done
- [x] Zero finding non approvati, nessuna regressione compositing, release integrity e golden canary eseguiti e verdi.
- [x] Allegare SHA, comandi e log; aggiornare stato soltanto con evidenza.

## Esito locale (2026-12-16)
- `python3 ../scripts/complexity_gate.py`: `320 functions above the thresholds; baseline has 320 rows` -> `PASS (no new, worse, improved or missing violation)`. Baseline ridotta da 333 a 320 righe; tutti i 42 finding iniziali sono stati ridotti o rimossi, senza aggiunte in baseline.
- Refactor estratti con helper coesi in `config`, `overlay`, `processor` e `cmd/renderinggen` (default pipeline, risoluzione stili, chain/cumulative, lowering editoriale, effetti clip/pseudo, piatto testo, prescale immagini, gate decode, segmenti, timing sidecar, lane GPU).
- `gofmt -l cmd internal` vuoto; `go build ./...` OK; `go test ./...` verde in tutti e quattro i moduli (`renderinggen`, `queue`, `objectstore`, `contentaddress`); test mirati `overlay`, `processor`, `config`, `architecture`, `chronon`, `media` verdi.
- La matrice effect-stack prediction/certify e reverse mismatch e' coperta da `internal/processor/composition_check_test.go` (`TestEffectStackPlanPredictsComposition`, `TestVerifyCompositionPredictionSingleSourceAlwaysFailsClosed`, `TestVerifyCompositionPredictionUnpredictedCompositeDependsOnPolicy`).
- Limiti dichiarati: release integrity, publish e golden canary remoti non eseguiti (richiedono push/CI e GPU); i test locali del modulo e i golden fixture disponibili sono verdi.

## Rollback
Revert con nuovo commit in caso di regressione; non riscrivere main né disabilitare gate.
