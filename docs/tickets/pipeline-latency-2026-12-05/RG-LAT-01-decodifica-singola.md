# RG-LAT-01 — Una sola decodifica per artefatto

- **Priorità:** P2
- **Stato:** aperto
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

- [ ] Una sola funzione di decisione (una costante/table in un punto) sceglie
      `full` o `sampled` a partire da fatti dell'artefatto (durata e, se serve,
      dimensione), con una tabella di test che copre i bordi della soglia.
- [ ] Per un artefatto nella classe `full`: **un solo processo ffmpeg**, e
      `worker_decode_sampled` non viene scritto.
- [ ] Per un artefatto nella classe `sampled`: restano le tre passate; un
      fallimento del sample escala a **una** decodifica completa e solo quella
      può rifiutare l'artefatto (nessun rifiuto su un verdetto sample).
- [ ] Il path di escalation può aggiungere la decodifica completa: è il prezzo
      del fail-closed, non il caso normale, e viene registrato in
      `worker_decode_escalated`.
- [ ] Un test con seam di conteggio (tool finto) asserisce il numero di processi
      per classe e per esito (accettato/rifiutato); `decode_test.go` e
      `receipt_verify_test.go` restano verdi.
- [ ] `worker_decode_us` resta la somma di **tutte** le decodifiche
      dell'artefatto (sample + eventuale full), non solo l'ultima.
- [ ] La soglia è calibrata con un benchmark su tre durate (≤10 s, ~20 s,
      ≥60 s) e l'evidenza è allegata al ticket. Se il crossover non è stabile,
      la soglia non viene introdotta e il ticket resta aperto con il motivo.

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
