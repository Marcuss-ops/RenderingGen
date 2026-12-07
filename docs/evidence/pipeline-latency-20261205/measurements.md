# Misure — latenza dei job del worker, 2026-12-04

**Origine:** analisi read-only dei job del worker RenderingGen del 2026-12-04,
base dei ticket `RG-LAT-01`…`RG-LAT-03`.
**Stato:** misure di una singola finestra su host di sviluppo; non sono una
baseline CI e non vanno citate come speedup misurato di una modifica.

## Metodo

- Sorgente: `journalctl -u renderinggen-worker --since '2026-12-04 17:07'
  --until '2026-12-04 20:25' -o cat`, una riga JSON per job.
- Timestamp journald in nanosecondi, troncati a microsecondi; le fasi arrivano
  dai campi `_ms`/`_us` scritti dal worker (`prepare`, `gpu_lane_wait`,
  `render`, `post`, `total`).
- Popolazione: 102 job `render_segment`/`overlay.render`, 15 parent, 98
  completati; un job fallito con 5 retry
  (`processor: render: ipc render stalled`).
- La lane wait è un intervallo **dentro** il wall del job, non una fase
  additiva: non va sommata a `total_ms` né alle altre fasi.

## Latenza per job (secondi)

| fase | p50 | p90 | max |
|---|---:|---:|---:|
| wall del job | 48,4 | 196,1 | 378,9 |
| prepare | 0,0709 | 0,256 | — |
| lane wait | 28,1 | 193,3 | 331,2 |
| render | 17,2 | 31,7 | 184,2 |
| post | 2,63 | 4,19 | 12,0 |

## Quote sul wall cumulato (98 job)

| fase | minuti | quota |
|---|---:|---:|
| lane wait | 94,4 | 72,0% |
| render | 32,0 | 24,4% |
| post | 4,5 | 3,4% |
| prepare | 0,2 | 0,1% |
| **totale** | **131,1** | **100%** |

**Attenzione al denominatore.** Le quote sono sul wall *cumulato dei job*, non
sul tempo di calendario della lane. Nella finestra (198 min) i 32,0 min di
render corrispondono a una lane occupata per circa il 16% dello span. Un lane
wait al 72% del wall cumulato non significa quindi "GPU occupata al 72%": dice
che i job pronti aspettano, mentre la lane resta inattiva in parte della
finestra. Le due letture vanno tenute separate (vedi `RG-LAT-02`).

## Post-processing

Su 101 finalizzazioni osservate:

| voce | secondi | quota del post |
|---|---:|---:|
| decodifica sampled (3 passate) | 146,1 | 51,9% |
| canonical pass (x264) | 57,4 | 20,4% |
| altro (probe, count, hash, store, ledger, upload) | ~78 | 27,7% |

"Altro" non è ulteriormente scomposto nel journal.

## Benchmark (eseguiti in `renderinggen`)

```bash
go test -run '^$' \
  -bench 'BenchmarkOverlayCompileSemantic|BenchmarkPrepareJob|BenchmarkHashioSHA256|BenchmarkCanonicalizeOutputDecision' \
  -benchtime=2x -benchmem ./internal/processor ./internal/overlay
```

| benchmark | risultato |
|---|---|
| `BenchmarkHashioSHA256` | 3,26 s / 256 MiB → 82,40 MB/s |
| `BenchmarkPrepareJob` | 78 ms/op |
| `BenchmarkOverlayCompileSemantic` | 1,64 ms/op |
| `BenchmarkCanonicalizeOutputDecision/source_probe` | 87 ms |
| `BenchmarkCanonicalizeOutputDecision/receipt-certified` | 0,20 ms |

## A/B decodifica locale

Clip sintetica 1920×1080 @24 fps, 9 s, `libx264 -preset veryfast -crf 23`;
3 ripetizioni:

| modalità | tempi |
|---|---|
| 3 passate sample (`media.ValidateDecodeSampled`) | 3,1–4,0 s |
| una decodifica completa (`ffmpeg -v error -xerror -i file -f null -`) | 1,6–2,2 s |

Sul clip breve il sample costa più di una decodifica completa. Non è una misura
su artefatti reali né su clip lunghi: la soglia va calibrata con il benchmark
richiesto da `RG-LAT-01`.

## Span per run (le due run più grandi della finestra)

| run | job | span | render |
|---|---:|---:|---:|
| `figlio-riina-reazione-20261204-v2` | 20 | 774 s | 391 s |
| `contorno-nuovi-video-20261204-v1` | 13 | 2609 s | 544 s |

## Limiti

- Una sola finestra, host di sviluppo; i workspace vengono cancellati e non
  esiste uno storico job interrogabile, quindi la misura non è replicabile da
  CI così com'è.
- Le quote sono sul wall cumulato, non sul tempo di calendario della lane.
- Microbenchmark e clip sintetica non sostituiscono un A/B su job reali.
- Il journal non registra il numero di processi ffmpeg: il conteggio delle
  passate viene dal codice, non dalla telemetria.

## Replay RG-LAT-02 — finestra reale 2026-12-07

**Origine:** `journalctl -u renderinggen-worker --since '2026-12-07 00:00'
--until '2026-12-07 11:52' -o cat`, cioè la finestra reale più recente prima del
restart del worker alle 11:52 UTC. Stesse righe JSON per job della sezione
precedente (`lane_wait_ms` da `job_state=waiting_gpu`, `render_ms` da
`item_metrics`).

**Popolazione:** 43 job `render_segment`, 2 parent
(`albano-romina-20261207-deployed-validation` e `…-r1`), `gpu_lanes=1`,
`pipeline_workers=3` — la configurazione live dell'host.

| fase | p50 | p90 | max | somma |
|---|---:|---:|---:|---:|
| lane wait | 9,1 s | 15,6 s | 17,3 s | 7,0 min |
| render | 4,8 s | 6,6 s | 10,5 s | 3,6 min |

**Span per run:** 1465 s (run principale, 42 figli), 1 s (`…-r1`, un figlio).
Finestra osservata: 3137 s.

**Conclusione sul numero di lane:** `p50(lane_wait) = 9,1 s` contro
`p50(render) = 4,8 s`, quindi la regola di `internal/config/lane_parity.go`
(`p50(lane_wait) >= p50(render)` → non alzare le lane) **scatta anche in questa
finestra**. `gpu_lanes` resta 1; il seguito è il numero di daemon o il lookahead.

**Limite di questa finestra.** È stata registrata dal binario precedente, che non
espone `renderinggen_worker_lane_state_seconds_total`: il riparto idle / ready /
render esiste solo dal deploy di `00be410` in poi. Le quote di lane occupata
vanno quindi lette da quella serie su una finestra successiva, non da qui. Con
`gpu_lanes=1` non c'è nemmeno parallelismo di lane da separare: `ready` misura
l'hand-off, non la contesa tra lane.
