# [P1] Certificare 3 lane GPU e cache cross-episodio sotto carico reale

**Baseline:** a615af4. **Stato:** aperto; verifica runtime necessaria.
**Issue:** [#3](https://github.com/Marcuss-ops/RenderingGen/issues/3)

## Evidenza
Commit a615af4 modifica YAML (4 pipeline worker/3 GPU lane), bootstrap e capabilities. PipelineGen audit perf 04 e risoluzione 02/10: pre-deploy 675/1013 render ripetuti su 338 clip, gap GPU e precedente OOM; post-deploy solo readiness 3/3 a riposo. Una clip riusata con parametri diversi NON è automaticamente un cache hit.
## Procedura
1. Baseline 1/2/3 lane con lo stesso lotto deterministico e cache fredda/calda separata. Registrare per lane GPU busy, VRAM peak, RSS, CPU, prep/stage, queue vs execution, encode, socket stall, artifact storage; includere snapshot durante PrepareJob, ASR/embedding/Ollama se co-residenti. Usare configurazione esplicita versionata e stesso profilo.
2. Verificare global admission e budget VRAM effettivo per tutti i daemon, inclusi drop-in e servizi residenti; evitare doppia prenotazione o oversubscription. Se 3 non regge, abbassare slot dichiarati e producer insieme; niente fallback CPU silenzioso.
3. Tracciare render key e reason cache miss su due episodi con placement ripetuti. Identità deve includere byte sorgente, source window/frame grid, plan normalizzato, lingua/cue/font, effetti, renderer/encoder revision e profilo. Riusare solo artifact verificato con HEAD/sha, singleflight per key nel componente che ne possiede la cache. Non inventare una seconda cache nel worker se producer è authority.
4. Provare fault injection: un daemon stall/OOM in staging, cancel, queue lease, artifact già presente, versione diversa, file mancante. Retry solo lavoro necessario; nessuna duplicazione di completamento. Coordinare ticket readiness per-socket.
## DoD
Report A/B/C con p50/p95 wall/frame, lane utilization, cache hit per equivalenza effettiva, VRAM peak sotto budget, zero OOM/lease scadute e parity dei frame/codec. Scelta 2/3 lane basata su throughput misurato e qualità; riusare test esistenti, rollback documentato. Non riaprire native AVCC remux già implementato senza prova regressione.
