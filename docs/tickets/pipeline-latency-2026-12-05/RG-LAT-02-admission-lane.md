# RG-LAT-02 — L'ammissione alla GPU è legata alla lane

- **Priorità:** P1
- **Stato:** chiuso il 2026-12-07; test lease oltre il TTL e replay della
  finestra reale allegati.
- **Owner canonico:** `renderinggen/cmd/renderinggen/worker_pools.go` +
  `renderinggen/internal/processor/gpu_lane_wait.go`
- **Origine:** analisi job 2026-12-04
  ([misure](../../evidence/pipeline-latency-20261205/measurements.md))

## Evidenze

- `renderinggen/cmd/renderinggen/worker_pools.go:105` — `runPrepPool` è
  dimensionato da `pipeline_workers`, non da `gpu_lanes`.
- `worker_pools.go:272` — il prep worker si blocca sul send verso `prepCh`
  (rendezvous) tenendo un workspace già preparato.
- `worker_pools.go:314-319` — la lane riceve da `prepCh`; l'ordine è quello con
  cui il runtime sblocca i sender, non l'ordine della coda né del run.
- `renderinggen/config.yaml:5,18` — `pipeline_workers: 3` e `gpu_lanes: 2`
  sono due valori indipendenti; con un solo socket/daemon il valore effettivo
  di lane concorrenti è 1 (`internal/chronon/socket_spread.go:6-12`).
- `internal/config/lane_parity.go:14-17` — la regola già scritta nel repo:
  con `p50(lane_wait) >= p50(render)` non si alzano le lane. Nella finestra
  misurata: 28,1 s contro 17,2 s, quindi la regola è già scattata.
- Misura: 94,4 min di lane wait su 98 job (72,0% del wall cumulato), p90
  193,3 s, max 331,2 s; ma la lane è occupata solo ~16% dello span della
  finestra (32,0 min di render su 198 min). Le due quote hanno denominatori
  diversi e vanno lette insieme, non una al posto dell'altra.

## Fatto / rischio

L'ammissione esiste già — il rendezvous `prepCh` è il punto in cui la lane
accetta un job — ma non ha un proprietario né un ordine:

1. **Nessun limite proprio.** Il numero di job preparati in attesa dipende da
   `pipeline_workers` (3), non dalle lane disponibili. Ogni job in attesa tiene
   un workspace (spesso tmpfs) e ha già fatto materializzazione e prefetch.
2. **Nessuna affinità di run.** Con 15 parent e ~7 figli ciascuno, la lane
   mescola i figli di run diverse. Ogni parent termina solo dopo il proprio
   ultimo figlio: span 774 s contro 391 s di render in una run, 2609 s contro
   544 s nell'altra.
3. **Attesa e occupazione non sono distinte.** `gpu_lane_wait` dice quanto un
   job pronto aspetta, non se la lane era ferma per assenza di lavoro o perché
   stava renderizzando. Senza questa distinzione non si può decidere se il
   collo di bottiglia sia la lane, il numero di daemon o l'arrivo dei job.

Il rischio principale è opposto a quello che sembra: ridurre il backlog di
preparati senza misurare sposta l'attesa **prima** del claim, dove non è più
visibile, e non riduce il wall. Per questo il ticket cambia il proprietario
dell'ammissione e la sua osservabilità, non solo la dimensione del pool.

## Criteri di accettazione

- [x] L'ammissione ha un solo proprietario (la lane), con una coda pronta
      limitata: con `gpu_lanes=L` e `admission_lookahead=A` (default 1) il
      numero di job preparati e non ancora ammessi non supera `A` per lane.
      Test con lane ferma: il terzo job non viene preparato.
      (`TestAdmissionQueueBoundsPreparedJobs`, `TestAdmissionQueueBoundsReadyQueue`)
- [x] `pipeline_workers` non dimensiona più il backlog di preparati: resta il
      grado di parallelismo CPU, ma il numero di workspace in attesa è governato
      da `gpu_lanes + lookahead`.
- [x] L'ordine di ammissione è per run (parent) con rotazione/aging: un run non
      può monopolizzare la lane oltre un gruppo di figli, e nessun run resta
      fermo mentre un altro avanza all'infinito. Test sintetico con due parent:
      entrambi progrediscono (`TestAdmissionQueueRotatesParents`, ordine
      A1→B1→A2→B2). Lo span del secondo parent non è ancora misurato: richiede
      il replay live del criterio 7.
- [x] Nuove metriche separano: lane senza lavoro, lane con job pronti in coda,
      lane che renderizza. `gpu_lane_wait` resta per job e **non** viene sommato
      a `total_ms`. La somma delle tre voci spiega lo span della lane.
      (`renderinggen_worker_lane_state_seconds_total{state="idle|ready|render"}`,
      `TestLaneAccountingSplitsIdleReadyRender`). L'intervallo **aperto** viene
      riversato nel counter ogni `laneStateBeatInterval` (15 s): senza il beat
      una lane ferma non esporta nulla, perché il counter esiste solo quando lo
      stato cambia, e i tre stati non sommano allo span. Il beat non conta due
      volte lo stesso tempo (`TestLaneAccountingBeatExportsAnOpenInterval`).
- [x] Lease e heartbeat sopravvivono a un'attesa lunga: il rinnovo del lease e
      il tick `frames=0` continuano durante l'ammissione (test con lane ferma
      oltre il TTL di lease, nessun 409 e nessun doppio render).
      `TestAdmissionWaitKeepsLeaseAndHeartbeatAlive`: budget saturo di proposito,
      attesa di 4× il TTL di lease con rinnovi e tick entrambi ≥ 2, hand-off che
      resta bloccato finché un token non torna e che poi consegna **un solo** job
      alla coda pronta (nessun doppio render). Il seam `withLeaseVoid` resta
      coperto da `TestWithLeaseVoidAbortsWorkWhenTheLeaseIsLost`.
- [x] Il prefetch resta dov'è oppure si sposta all'ammissione **solo** se l'A/B
      mostra un beneficio su lane wait o durata del render; altrimenti resta
      invariato e il motivo è scritto nel ticket.
      Resta invariato: nessun A/B disponibile, e spostarlo senza misura
      sposterebbe l'attesa prima del claim, fuori dall'osservabilità.
- [x] Replay della finestra registrata (o di 3 run reali): p50/p90 di lane wait,
      lane idle e span per run allegati. Se `p50(lane_wait) >= p50(render)`
      resta vero, il ticket **non** alza `gpu_lanes`: la conclusione è sul
      numero di daemon o sul lookahead, non sulle lane.
      Replay della finestra reale 2026-12-07 00:00–11:52 UTC (journald del worker,
      43 job `render_segment`, 2 run) in
      [`measurements.md`](../../evidence/pipeline-latency-20261205/measurements.md#replay-rg-lat-02--finestra-reale-2026-12-07):
      lane wait p50 9,1 s / p90 15,6 s / max 17,3 s contro render p50 4,8 s /
      p90 6,6 s / max 10,5 s; span per run 1465 s e 1 s. `p50(lane_wait) >=
      p50(render)` **resta vero**, quindi `gpu_lanes` non viene alzato. Il
      riparto idle/ready/render arriva dalla nuova serie solo dal deploy in poi
      (la finestra è stata registrata dal binario precedente, che non la espone).

## Implementazione offline (2026-12-07)

- `cmd/renderinggen/admission_queue.go` possiede il punto di ammissione:
  - token di preparazione `gpu_lanes*(admission_lookahead+1)`, acquisito
    **prima** di `PrepareJob` e rilasciato solo dopo `RunGPU`; il token del job
    che sta renderizzando resta quindi nel budget, e `pipeline_workers` non
    può più determinare il numero di workspace pronti;
  - coda pronta `gpu_lanes*admission_lookahead`, con `enqueue`/`dequeue`
    context-aware;
  - rotazione per parent: si serve il run con lo score `lastServed` più basso
    (0 per un run mai servito), quindi un nuovo run entra davanti al backlog
    del run corrente.
- `runPrepPool` acquisisce il token dentro `withLeaseVoid`, insieme a
  `PrepareJob` e all'enqueue, così il rinnovo non si interrompe durante
  l'attesa. L'heartbeat `frames=0` parte **prima** del token, non solo prima
  dell'enqueue, così anche un budget di ammissione pieno non invecchia il claim
  in un falso stallo. `runGPULane` rilascia il token e chiude l'intervallo di
  stato dopo il render.
- `pipeline.admission_lookahead` (default 1) è validato in config; il valore
  negativo fallisce il load.
- Nuova serie Prometheus
  `renderinggen_worker_lane_state_seconds_total{state="idle|ready|render"}`;
  `gpu_lane_wait_seconds` resta invariata e per-job. La somma dei tre stati è
  l'intervallo della lane; `ready` deve restare vicino a zero, un suo crescita
  indica un collo di bottiglia nell'hand-off, non nell'arrivo dei job.
- Prefetch invariato (nessun A/B); il criterio 5 resta aperto per il test
  dedicato oltre il TTL.

Verifica: `go test -count=1 ./cmd/renderinggen ./internal/config
./internal/workermetrics` → **PASS**; `go build ./cmd/renderinggen` → **OK**.

## Nota di lettura delle metriche

Con il token acquisito **prima** di `PrepareJob`, l'attesa da claim a
preparazione cade fuori dal `total_ms` (il cui cronometro parte dentro
`PrepareJob`). Di conseguenza `gpu_lane_wait_ms` misura ora solo l'intervallo tra
preparazione ed enqueue, ed è piccolo **per costruzione**: non va letto come "il
collo di bottiglia della lane è sparito". Il tempo che un job passa in coda per
la GPU è descritto da `lane_state_seconds_total` (la lane è `ready` quando ha già
un job preparato e non riesce a servirlo subito) e dalla durata del claim, non da
`gpu_lane_wait_ms` da sola. Le due letture vanno tenute insieme, come già
prescrive `measurements.md`.

## Seguito

Con `p50(lane_wait) >= p50(render)` ancora vero, il seguito non è alzare le
lane: è il numero di daemon Chronon (`chronon.socket_paths`) o il lookahead. Il
primo passo è la nuova serie `lane_state_seconds_total` su una finestra con
traffico reale, per separare "lane ferma perché non arriva lavoro" da "lane
ferma perché il job non è ancora preparato".

## Fuori perimetro

- Aggiungere socket/daemon o alzare `gpu_lanes`: la topologia certificata
  (`gpu_lanes: 2` su 3 socket) resta quella del repo; il caso 3 lane → OOM è
  documentato in `config.yaml:12-18` e non va riaperto senza A/B VRAM.
- Rendere concorrente il submit dei figli lato producer: se il replay mostra
  lane inattiva per assenza di job, il seguito è un ticket sul producer, non un
  allargamento dell'ammissione.
