# RG-LAT-01 — Una sola decodifica per artefatto

- **Priorità:** P2
- **Stato:** CHIUSO (2026-12-07) — la modalità segue l'artefatto tramite
  `media.DecodeModeFor`; soglia a 10 s, calibrata e documentata in
  [`evidence/decode-mode-benchmark.md`](../../../evidence/pipeline-latency-20261205/decode-mode-benchmark.md),
  con script riproducibile accanto. Verifiche: `go test ./internal/media/
  ./internal/processor/ -count=1` verdi.
- **Owner canonico:** `renderinggen/internal/media/decode.go` +
  `renderinggen/internal/processor/receipt_verify.go`
- **Origine:** analisi job 2026-12-04
  ([misure](../../evidence/pipeline-latency-20261205/measurements.md))

## Evidenze

- `renderinggen/internal/media/decode.go:75-93` — `ValidateDecodeSampled`
  lancia **tre processi ffmpeg seriali** (traversal dei keyframe, testa, coda).
- `renderinggen/internal/processor/receipt_verify.go:165-214` — sotto
  `sample` il gate esegue prima le tre passate e, se una fallisce, una
  decodifica completa. Il full decode è raggiunto anche quando sarebbe stato
  più economico dell'unico sample.
- `renderinggen/internal/processor/segments.go:361-365` — il path dei segmenti
  può pagare un'ulteriore `CountDecodedFrames` (decodifica completa) quando il
  receipt non certifica il conteggio.
- Misura: 146,1 s di decodifica sampled su 101 finalizzazioni (51,9% del post).
  Sul clip 1080p di 9 s: 3,1–4,0 s per le tre passate contro 1,6–2,2 s per una
  decodifica completa.
- Il wall mediano dei job è 48,4 s e il render mediano 17,2 s: gran parte degli
  artefatti è nella fascia in cui il full decode può costare meno del sample.

## Fatto / rischio

La scelta della modalità di decodifica non dipende dall'artefatto: `sample` è
una politica globale che paga sempre tre avvii di processo e tre traversal,
anche quando una sola decodifica completa sarebbe più rapida. La soglia non
esiste, quindi il costo del gate non è proporzionale a ciò che deve provare.

Il rischio inverso è di "semplificare" a una decodifica completa sempre: sui
clip lunghi il sample è la modalità economica e va mantenuto. Il ticket deve
spostare la scelta, non eliminare una delle due modalità.

## Criteri di accettazione

- [x] Una sola funzione di decisione (una costante/table in un punto) sceglie
      `full` o `sampled` a partire da fatti dell'artefatto (durata e, se serve,
      dimensione), con una tabella di test che copre i bordi della soglia.
      `media.DecodeModeFor(durationUS)` + `media.FullDecodeMaxDuration`;
      `decode_mode_test.go` copre 0, negativo, 1 µs, 9 s, soglia−1 µs, soglia,
      soglia+1 µs, 20 s, 1 h e `MaxInt64` (nessun overflow che trasformi una
      timeline lunga in classe `full`).
- [x] Per un artefatto nella classe `full`: **un solo processo ffmpeg**, e
      `worker_decode_sampled` non viene scritto.
      `TestSampleTierDecodesAShortArtifactOnce` (1 chiamata al gate completo,
      0 passate sample, `worker_decode_sampled` assente).
- [x] Per un artefatto nella classe `sampled`: restano le tre passate; un
      fallimento del sample escala a **una** decodifica completa e solo quella
      può rifiutare l'artefatto (nessun rifiuto su un verdetto sample).
      Comportamento preesistente, ancora pinnato da
      `TestSamplePolicyEscalatesToTheCompleteDecodeWhenTheSampleFails` e
      `TestSamplePolicyRejectsOnlyWhenTheEscalatedDecodeFails`.
- [x] Il path di escalation può aggiungere la decodifica completa: è il prezzo
      del fail-closed, non il caso normale, e viene registrato in
      `worker_decode_escalated`.
- [x] Un test con seam di conteggio (tool finto) asserisce il numero di processi
      per classe e per esito (accettato/rifiutato); `decode_test.go` e
      `receipt_verify_test.go` restano verdi.
      `TestSampleTierDecodesALongArtifactSampled` (1 sample, 0 full) e
      `TestFullClassRejectionNeedsTheCompleteDecode` (1 full, 0 sample, rifiuto).
- [x] `worker_decode_us` resta la somma di **tutte** le decodifiche
      dell'artefatto (sample + eventuale full), non solo l'ultima. Nella classe
      `full` l'unica decodifica è quella completa; nel ramo `sampled`
      `decodeUS` accumula sample + escalation.
- [x] La soglia è calibrata con un benchmark su tre durate (≤10 s, ~20 s,
      ≥60 s) e l'evidenza è allegata al ticket. Il crossover misurato è a
      13–14 s, dentro il rumore: la soglia è stata messa a 10 s, due secondi
      sotto la banda ambigua, non al crossover.

## Implementazione e misure (2026-12-07)

- `internal/media/decode_mode.go` — `DecodeModeFor(durationUS)` è l'unico punto
  di decisione; `FullDecodeMaxDuration = 10 s` porta la tabella misurata nel
  proprio commento. Durata ignota (`<= 0`) → `sampled`: un artefatto senza fatti
  non deve poter pagare una decodifica completa su una timeline lunga.
- `internal/processor/receipt_verify.go` — nella classe `full` il ramo `sample`
  esegue **una** decodifica completa, non scrive `worker_decode_sampled` e
  registra solo `worker_decode_us`/`worker_decode_verified`.
- `internal/processor/receipt_identity.go` — `verifyArtifactReceiptOfDuration`
  è lo stesso corpo di `verifyArtifactReceipt`, con la durata in più: nessuna
  seconda autorità, cambia solo quale gate usa il tier `sample`.
- `internal/processor/finalize_job.go` — la durata arriva dal probe che il job
  ha già eseguito (`probe.DurationUS`), quindi la decisione non costa un
  processo in più. I job senza probe strutturale restano su `sampled`.
- `internal/media/decode_mode_test.go`,
  `internal/processor/receipt_verify_decode_mode_test.go` — bordi della soglia e
  conteggio dei processi per classe ed esito.

Costo misurato sul cluster di riferimento (host 24 vCPU, ffmpeg 7.0.2-static,
1080p30, mediana di 9 giri alternati):

| durata | decodifica completa | sample (3 passate) | differenza |
|---|---:|---:|---:|
| 9 s | 727 ms | 853 ms | full −15% |
| 20 s | 1180 ms | 856 ms | sample −27% |
| 60 s | 2862 ms | 1189 ms | sample −58% |

Il crossover cade a 13–14 s, dove le due mediane si incrociano dentro la
variabilità della macchina (a 13 s il massimo del full è 1045 ms, il minimo del
sample 831 ms). Da qui la soglia a 10 s: nel tratto non ambiguo il full vince di
11–16%, e sopra 16 s vince il sample di 17–27%.

**Limite da leggere prima di quotare un risparmio:** la premessa del ticket
(3,1–4,0 s per il sample contro 1,6–2,2 s per il full su un clip di 9 s, rapporto
~2×) **non si è riprodotta** su questo host: con il binario statico le tre
passate costano circa quanto una decodifica completa, e il guadagno della
decisione è 85–125 ms per artefatto breve. La direzione è confermata, l'ampiezza
no. Va rifatto il benchmark sull'immagine del worker
(`DURATIONS="9 20 60" evidence/pipeline-latency-20261205/decode-mode-benchmark.sh <clip>`)
prima di dichiarare un risparmio in produzione.

## Note di implementazione (non vincolanti)

- La forma minima è: `full` sotto la soglia misurata, `sample` sopra. Non serve
  un nuovo tier né un cambio di config: la policy `sample` continua a
  significare "verifica campionata con escalation", cambia solo il ramo scelto
  per un artefatto breve.
- Un sample a **un solo processo** (più output ffmpeg nella stessa invocazione)
  è ammesso solo se un test dimostra la stessa copertura (truncation ovunque,
  catena di riferimento in testa, coda fino a EOF) e lo stesso fail-closed.
  Non è un prerequisito.
- Non toccare `segmentFrameCountIsCertified`: la sua regola (saltare il count
  solo quando il receipt lo prova) è già quella giusta; il ticket riguarda il
  gate di decodifica, non il conteggio dei frame.
