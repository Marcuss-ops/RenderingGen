# RG-LAT-03 — Un solo finalizer per artefatto

- **Priorità:** P2
- **Stato:** aperto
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

- [ ] Esiste un solo finalizer per artefatto; il path single-output e quello
      per-segmento passano dalla stessa funzione (o dallo stesso seam), non da
      due orchestrazioni parallele.
- [ ] Il finalizer porta con sé i fatti già provati (identità, probe, frame
      count, esito receipt) e non li ricalcola: un artefatto accettato ha
      **una** passata di decodifica, zero se il receipt prova la decodifica.
      Un test con seam di conteggio lo asserisce.
- [ ] La metrica `artifact_decode_passes` (nome da concordare con
      `metricnames`) è registrata per artefatto e proiettata nel ledger; il
      path di escalation è contato a parte, non nascosto nel totale.
- [ ] Il canonical pass resta **post-lane** e **prima** di hash/store; il test
      di placement esistente (`TestFinalizeJobRunsCanonicalPassAfterTheGpuLane`)
      resta verde.
- [ ] Il numero di encode canonical per batch resta N+1 e il concat packet-copy
      resta rifiutato: il ticket non cambia il contratto di cadenza GOP. Se in
      futuro lo si vuole rimuovere, serve un ticket separato con la decisione
      downstream.
- [ ] Replay di 3 job reali: wall del post, numero di passate per artefatto e
      quota di `worker_decode_us` allegati. Se il numero di passate non scende,
      il ticket resta aperto con il motivo (il collo di bottiglia è altrove).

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
