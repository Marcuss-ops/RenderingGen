# RG-AUD-07 — Benchmark statisticamente validi e baseline confrontabile

- **Stato:** DONE (2026-12-05)
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 13 (parziale: «no statistically valid
  benchmark comparison»)

## Evidenza

Tutti i benchmark sono stati eseguiti con `-benchtime=1x`, quindi una sola
iterazione (`MEASUREMENTS.md` §8):

| Benchmark | Tempo | Allocazioni |
|---|---:|---|
| `BenchmarkCompileSemantic` (overlay) | 110,6 ms/op | — |
| `BenchmarkOverlayCompileSemantic` (processor) | 5,47 ms/op | 4.464 alloc/op |
| `BenchmarkPrepareJob` | 341 ms/op | 1.442.275 alloc/op |
| `BenchmarkCanonicalizeOutputDecision/source_probe` | 367 ms/op | 1.077 alloc/op |
| `BenchmarkHashioSHA256` | 7,73 s/op | 34,73 MB/s |

Una sola iterazione non ha varianza, non ha intervallo e non è confrontabile:
i numeri sono una verifica di forma, come dichiarato.

## Perché è un problema

Senza varianza e senza baseline, nessuna modifica può essere dichiarata più
veloce o più lenta, e nessuna regressione di allocazioni può essere colta. È il
presupposto mancante sia per RG-AUD-01 (profilo) sia per chiunque tocchi il
percorso di compilazione o di prepare, che sono i due hotspots di churn.

## Criteri di accettazione

- [x] I benchmark hanno durata sufficiente: `-benchtime=200ms` (o `-count=10`)
      con `-benchmem`, su host dichiarato e con Go/driver registrati.
- [x] Esiste una baseline versionata (es. `testdata/bench/baseline.txt`) e un
      target `make bench-compare` che esegue `benchstat` fra baseline e run
      corrente.
- [x] La soglia di rumore è dichiarata (es. nessuna azione sotto il 5% di
      delta); il confronto produce un report, non un test flaky.
- [x] Nessun benchmark asserisce wall-clock dentro `go test` normale: se serve
      un gate, è un budget di regressione ampio e documentato, oppure resta un
      report.
- [x] Il ticket distingue benchmark di unità (compile, hash) da benchmark di
      percorso completo (`BenchmarkPrepareJob`) e indica quale usa quale
      fixture.
- [x] Evidenza della prima baseline e di un confronto baseline↔baseline
      (rumore misurato) in `docs/evidence/render-audit-20261203/`.

## Esito (2026-12-05)

- **Comando e host:** `-benchtime=200ms -benchmem -count=10` su `./internal/overlay`
  e `./internal/processor`; Go 1.25, Intel Xeon E3-12xx v2 (Ivy Bridge, IBRS),
  24 thread. Gli 8 benchmark producono 10 campioni ciascuno (80 righe).
- **Baseline versionata:** `renderinggen/testdata/bench/baseline.txt`;
  `make bench-baseline` la rigenera, `make bench-compare` esegue `benchstat`
  sulla baseline contro un run fresco. È un report: nessuna asserzione
  wall-clock è entrata in `go test`.
- **Rumore baseline↔baseline misurato** (report completo in
  `docs/evidence/render-audit-20261203/bench-noise-baseline-vs-baseline.txt`):
  geomean `sec/op` **+9,85%**, con delta individuali da **−26,57%** a
  **+23,12%**; `B/op` e `allocs/op` restano entro l'1% per 7 benchmark su 8 (la
  sola eccezione è `BenchmarkPrepareJob`, ±288–366% su wall-clock e ±183–299%
  su `B/op`).
- **Soglia dichiarata:** il 5% dell'esempio non è raggiungibile su questo host.
  Un delta wall-clock sotto il **30%** è rumore; solo le allocazioni
  (`allocs/op`, stabile entro l'1%) sono un segnale azionabile con
  `-count=10`. Il confronto resta un report, non un gate.
- **Unità vs percorso completo:** `BenchmarkCompileSemantic*`,
  `BenchmarkOverlayCompileSemantic`, `BenchmarkHashioSHA256` e
  `BenchmarkCanonicalizeOutputDecision*` misurano unità; `BenchmarkPrepareJob`
  misura il percorso prepare completo (workspace, asset, pre-scale) con la
  fixture inline del ticket. La prima baseline era inutilizzabile perché i log
  interleaved spezzavano le righe e facevano scartare due benchmark a
  benchstat: ora `silenceBenchmarkLogs` li silenzia durante i benchmark e tutti
  gli 8 sono presenti.
- **Evidenza:** `bench-baseline.txt`, `bench-second-run.txt` e
  `bench-noise-baseline-vs-baseline.txt` in
  `docs/evidence/render-audit-20261203/`.

## Non obiettivi

- Nessuna dichiarazione di speedup: il ticket produce la capacità di misurare,
  non un'ottimizzazione.
- Nessun benchmark in CI su runner condivisi come gate bloccante, salvo budget
  molto ampio e motivato.

## Verifica

```sh
cd renderinggen
go test -run '^$' -bench . -benchtime=200ms -benchmem ./internal/overlay ./internal/processor | tee /tmp/bench-new.txt
benchstat testdata/bench/baseline.txt /tmp/bench-new.txt
```
