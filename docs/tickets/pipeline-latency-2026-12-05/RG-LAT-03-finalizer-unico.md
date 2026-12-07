# RG-LAT-03 — Un solo finalizer per artefatto

- **Priorità:** P2
- **Stato:** implementato offline il 2026-12-07; resta aperto il replay di 3 job
  reali (criterio 6), non eseguibile finché il worker aggiornato non riceve
  traffico (verificato 2026-12-07 15:00Z: zero `render_segment` dal deploy).
- **Owner canonico:** `renderinggen/internal/processor/finalize_job.go` +
  `renderinggen/internal/processor/segments.go`
- **Origine:** analisi job 2026-12-04
  ([misure](../../evidence/pipeline-latency-20261205/measurements.md))

## Evidenze

- `renderinggen/internal/processor/finalize_job.go:177-228` — `FinalizeJob`
  orchestra in sequenza: canonical pass, segmenti, probe, receipt+decode gate,
  store. L'ordine è codificato nelle chiamate, non in un tipo che lo possiede.
- `finalize_job.go:200` e `:250` — `probeFinalizedOutput`/`probeFactsForFinalize`
  rileggono l'artefatto con ffprobe quando il receipt non basta.
- `finalize_job.go:208` — `verifyArtifactReceipt` esegue il gate di decodifica
  **dopo** il canonical pass, quindi sui byte già ri-encodati.
- `segments.go:318-365` — `verifySegmentOutput` ripete receipt, probe e, se il
  conteggio non è certificato, una `CountDecodedFrames` completa per ogni
  segmento.
- `renderinggen/internal/processor/canonical_overlay.go:46-58` — un batch
  segmentato produce N+1 encode (mirror + N segmenti); è un trade di contratto
  documentato, non un difetto da "aggiustare" con un concat.
- Misura: canonical pass 57,4 s (20,4% del post); decodifica sampled 146,1 s
  (51,9%); "altro" (probe, count, hash, store) ~78 s (27,7%).

## Fatto / rischio

Lo stesso artefatto viene aperto e riletto da più stadi indipendenti: encode
canonical (legge e ri-encoda tutti i frame), sample decode (traversal completo +
testa/coda), probe ffprobe, eventuale `count_frames`, hash. Due ottimizzazioni
locali esistono già — `probeFactsForFinalize` evita un probe, e
`segmentFrameCountIsCertified` evita un count — ma nessuna delle due è un
invariante: sono branch dentro funzioni lunghe, e un nuovo gate può aggiungere
una quarta passata senza che un test o il compilatore se ne accorgano. Il path
dei segmenti, inoltre, ricostruisce per ogni figlio fatti che il canonical pass
ha già prodotto.

Il rischio è di duplicare il finalizer per il path singolo e per i segmenti,
peggiorando la situazione. Il ticket deve creare **un** punto che possiede
l'ordine e i fatti, non due.

## Criteri di accettazione

- [x] Esiste un solo finalizer per artefatto; il path single-output e quello
      per-segmento passano dalla stessa funzione (o dallo stesso seam), non da
      due orchestrazioni parallele.
      Il seam unico è `verifyArtifactReceiptGates`: il path single-output lo
      usa con `decode=true`, il path per-segmento con `decode=false` e paga il
      proprio conteggio come unica passata. Lo store resta per-artefatto per
      contratto (un MP4 per item).
- [x] Il finalizer porta con sé i fatti già provati (identità, probe, frame
      count, esito receipt) e non li ricalcola: un artefatto accettato ha
      **una** passata di decodifica, zero se il receipt prova la decodifica.
      Un test con seam di conteggio lo asserisce.
      Single: `TestArtifactDecodePassesCountsTheDecodeActuallyRun` (0/1/2).
      Segmento: `TestVerifySegmentOutputPaysOneDecodeWhenTheCountIsNotCertified`
      (un solo count, policy decode mai chiamata) e
      `TestVerifySegmentOutputSkipsTheFullDecodeForACanonicalReceipt` (zero
      count quando il receipt certifica).
- [x] La metrica `artifact_decode_passes` (nome da concordare con
      `metricnames`) è registrata per artefatto e proiettata nel ledger; il
      path di escalation è contato a parte, non nascosto nel totale.
      `metricnames.ArtifactDecodePasses` è nella vocabulary; il valore vive in
      `artifact.Metrics`, la stessa mappa che il ledger e
      `processing_metrics` consumano. L'escalation resta
      `worker_decode_escalated`.
- [x] Il canonical pass resta **post-lane** e **prima** di hash/store; il test
      di placement esistente (`TestFinalizeJobRunsCanonicalPassAfterTheGpuLane`)
      resta verde.
- [x] Il numero di encode canonical per batch resta N+1 e il concat packet-copy
      resta rifiutato: il ticket non cambia il contratto di cadenza GOP. Se in
      futuro lo si vuole rimuovere, serve un ticket separato con la decisione
      downstream.
      Nessuna modifica al canonical pass o al muxer in questo intervento; la
      suite del processor resta verde.
- [ ] Replay di 3 job reali: wall del post, numero di passate per artefatto e
      quota di `worker_decode_us` allegati. Se il numero di passate non scende,
      il ticket resta aperto con il motivo (il collo di bottiglia è altrove).
      **Bloccato (verificato 2026-12-07 15:00Z):** il worker live esegue il
      binario nuovo da `12:57:53Z` (`/usr/local/bin/renderinggen` mtime
      `12:25:01Z`, `gpu_lanes=1 admission_lookahead=1`), ma da allora il
      journal non contiene **nessun** `render_segment`: senza traffico non
      esiste la finestra con `artifact_decode_passes` che il criterio chiede.
      Serve una run del Producer (uno `script.generate` con overlay) dopo il
      deploy, non una modifica al repository.

## Implementazione offline (2026-12-07)

- `verifyArtifactReceiptGates` è l'unico punto che applica receipt policy e
  decode promise; `verifyArtifactReceiptWithoutDecode` espone lo stesso seam
  senza il decode per chi ha già un gate più forte.
- Il path per-segmento usa il conteggio `CountDecodedFrames` come **unica**
  passata quando il receipt non certifica il frame count: prima pagava il gate
  policy (sample o full) e poi lo stesso conteggio. Quando il receipt certifica
  il count, il gate policy resta l'unica passata (o zero se il receipt prova la
  decodifica).
- `artifact_decode_passes` conta 0 (receipt prova), 1 (sample o full) o 2
  (sample fallito + full); l'escalation resta anche in
  `worker_decode_escalated`. In un batch i valori dei segmenti sono sommati in
  `prepared.Metrics` e la passata del clip specchio viene aggiunta, così il
  ledger del job è il totale reale.

Verifica: `go test -count=1 ./internal/processor ./internal/metricnames` →
**PASS** (59,5 s).

## Note di implementazione (non vincolanti)

- Il valore non è un nuovo package: è un tipo locale al package `processor`
  con un metodo `finalize(ctx, artifact) (result, error)` e uno struct di fatti.
  `probeFactsForFinalize` e `segmentFrameCountIsCertified` diventano metodi
  sullo stesso stato, così la regola "non ricalcolare" ha un solo posto.
- Non spostare il canonical pass sulla GPU lane e non fonderlo con il render:
  l'A/B in `canonical_profile.go` (39,86 s contro 5,81 s) già dice che la
  sessione singola è la strada sbagliata.
- Il conteggio delle passate va preso dal seam dei tool, non da un contatore
  globale: due job in post pool non devono contaminarsi.
