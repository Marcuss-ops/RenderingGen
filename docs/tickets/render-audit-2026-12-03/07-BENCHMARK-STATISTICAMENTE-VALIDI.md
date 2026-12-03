# RG-AUD-07 — Benchmark statisticamente validi e baseline confrontabile

- **Stato:** OPEN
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

- [ ] I benchmark hanno durata sufficiente: `-benchtime=200ms` (o `-count=10`)
      con `-benchmem`, su host dichiarato e con Go/driver registrati.
- [ ] Esiste una baseline versionata (es. `testdata/bench/baseline.txt`) e un
      target `make bench-compare` che esegue `benchstat` fra baseline e run
      corrente.
- [ ] La soglia di rumore è dichiarata (es. nessuna azione sotto il 5% di
      delta); il confronto produce un report, non un test flaky.
- [ ] Nessun benchmark asserisce wall-clock dentro `go test` normale: se serve
      un gate, è un budget di regressione ampio e documentato, oppure resta un
      report.
- [ ] Il ticket distingue benchmark di unità (compile, hash) da benchmark di
      percorso completo (`BenchmarkPrepareJob`) e indica quale usa quale
      fixture.
- [ ] Evidenza della prima baseline e di un confronto baseline↔baseline
      (rumore misurato) in `docs/evidence/render-audit-20261203/`.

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
