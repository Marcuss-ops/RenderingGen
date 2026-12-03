# RG-AUD-09 — I 3 gruppi `dupl` residui

- **Stato:** OPEN
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 12

## Evidenza

`dupl -t 120` su `renderinggen` riporta **3 gruppi** (`MEASUREMENTS.md` §6):

1. `internal/overlay/compile_path_bench_test.go:63,79` e `:86,102` — due corpi
   di benchmark identici (solo test).
2. `cmd/date-animation/main.go:150,181` e `cmd/map-tactical-fill/main.go:124,153`
   — boilerplate di flag e output condiviso da due comandi indipendenti.
3. `internal/overlay/animation_group_render_canary_test.go:569,596` e
   `:598,625` — due voci di tabella del canary (solo test).

Nessun clone in codice di libreria di produzione e nessuna regola di business
duplicata. La campagna del 29 novembre misurava 0 gruppi a `-t 80`; la
differenza è la soglia più bassa più i test nuovi, non una regressione.

## Perché è un problema

Non è un difetto funzionale: è debito di manutenzione. I due benchmark duplicati
divergono al primo cambio di fixture, e i due comandi CLI duplicano parsing e
stampa, quindi una correzione all'uno non arriva all'altro. È P3 proprio perché
nessun percorso di produzione è interessato.

## Criteri di accettazione

- [ ] Gruppo 1 e 3 (test): corpi condivisi tramite helper o tabella, senza
      nascondere i parametri che rendono leggibile il caso; i test restano
      eseguibili singolarmente con `-run`.
- [ ] Gruppo 2 (CLI): estrarre il boilerplate solo se esiste già un package
      condiviso adatto; altrimenti documentare perché i due comandi restano
      separati. Non introdurre un package nuovo per due chiamanti senza una
      terza occorrenza prevista.
- [ ] `dupl -t 120` su `renderinggen` riporta **0 gruppi**, oppure i gruppi
      residui sono elencati nel ticket con il motivo.
- [ ] `go build ./...` e i test dei package toccati verdi; `make verify` verde.
- [ ] `make quality-report` non mostra nuovi gruppi altrove.

## Non obiettivi

- Non alzare la soglia `-t` per far sparire i gruppi.
- Non toccare la logica dei comandi `date-animation` e `map-tactical-fill`
  oltre al boilerplate condiviso.

## Verifica

```sh
cd renderinggen
go run github.com/mibk/dupl@v1.1.0 -t 120 .
go test -count=1 ./internal/overlay/... ./cmd/date-animation ./cmd/map-tactical-fill
cd .. && make verify
```
