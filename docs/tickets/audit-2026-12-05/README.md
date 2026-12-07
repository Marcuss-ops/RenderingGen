# Audit RenderingGen — 2026-12-05

Ticket aperti dalla campagna di bonifica. Un ticket per finding; lo stato è aggiornato man mano.

| ID | Titolo | Priorità | Stato |
|---|---|---|---|
| P0-1 | Il set di riferimento wide non è il default e la doc usa quello stretto | P0 | risolto |
| P0-2 | Il wrapper ingoia gli errori SQLite e produce un export incompleto | P0 | risolto |
| P0-3 | Gate di conformità rosso su HEAD | P0 | risolto |
| P1-1 | Il path `-gc` ignora `Pinned`, lo sweep no | P1 | risolto |
| P1-2 | `job_type`: PostgreSQL normalizza/rifiuta, memory accetta tutto | P1 | risolto |
| P1-3 | L'ingresso coda ignora i campi JSON sconosciuti | P1 | risolto |
| P1-4 | La completezza del reference set è una lista manuale di 13 colonne | P1 | risolto |
| P1-5 | Il worker compila contro queue@v0.1.0, non contro il client locale | P1 | risolto |
| P2-1 | Grammatica content-address in tre copie | P2 | risolto |
| P2-2 | `claimbench` duplica il predicato di claim | P2 | risolto |
| P2-3 | Schema semantico in quattro posti | P2 | risolto |
| P2-4 | Fallback della execution policy nel worker | P2 | risolto |
| P2-5 | `Service.SubmitBatch` è morto | P2 | risolto |
| P2-6 | `storage.Get` copia i byte per ogni waiter | P2 | risolto |
| P2-7 | Claim PostgreSQL: 4 statement per job in una transazione con lock | P2 | chiuso (documentato) |
| P2-8 | Il pin del backend pubblicato salta in CI | P2 | risolto (2026-12-07) |
| P2-9 | `check_gpu_lane_profiles.py` hardcodes la topologia | P2 | risolto |
| P2-10 | Il reuse IPC si basa sul testo del daemon e sull'esistenza del file | P2 | risolto |
| P2-11 | `prepare_asset_resolve_ms` somma durate concorrenti e supera il totale | P2 | risolto |
| P2-12 | Le catene cumulative fanno sei passate full-frame per segmento in una funzione da CC 53 | P2 | risolto |
| P2-13 | `Notifier.Forget` scandisce due volte la coda e `present` è una seconda verità | P2 | risolto |
| P2-14 | La riga "Picker live" del README è una seconda SSOT dei conteggi e ha già derivato | P2 | risolto |
| P2-15 | `config.yaml` dichiara `gpu_lanes == len(socket_paths) == 3` ma il valore è 2 | P2 | risolto |
| P2-16 | `geofeatures.DefaultRegistry` nasconde l'errore e tiene un lock globale durante il parse | P2 | risolto |
| P3-1 | Due loop di long-poll duplicati | P3 | chiuso (rinviato) |
| P3-2 | `ProbeFileCached` non ha singleflight | P3 | risolto |
| P3-3 | `workerlog` scrive in modo sincrono e ingoia gli errori | P3 | chiuso |
| P3-4 | `StagingFinalize` rilegge e ricalcola l'hash | P3 | chiuso (accettato) |
| P3-5 | Il wrapper fa `.dump` di ogni SQLite ogni 30 minuti | P3 | chiuso (accettato) |
| P3-6 | Allowlist deadcode con alternative stale | P3 | risolto |
| P3-7 | Binari untracked/ignorati | P3 | risolto |
| P3-8 | Il test CI duplica i comandi esatti | P3 | risolto |
| P3-9 | Il test di sync del corpus salta senza sibling | P3 | risolto (2026-12-07) |
| P3-10 | `Service.SubmitIdempotent` mantiene un secondo percorso di idempotenza non atomico | P3 | risolto |
| P3-11 | Il blur della catena cumulativa è letto solo dal primo layer | P3 | risolto |

## Esito della seconda passata (2026-12-05)

Chiusi: **P2-7** (costo per-job documentato; senza PostgreSQL reale la misura
non è ottenibile e il criterio ammette il limite scritto), **P3-1** (rinvio
motivato: i due loop hanno side effect diversi e l'helper unico richiede un
refactor dei timer a rischio superiore al beneficio), **P3-3** (costo per riga
misurato con `BenchmarkSinkLog`: ~4,6 µs/op, 368 B/op, 5 alloc/op), **P3-4** e
**P3-5** (decisioni accettate, con la finestra di protezione del GC verificata
contro il timer da 30m).

P2-8 e P3-9 non sono più bloccati: nel workspace multi-repo il sibling
PipelineGen e il corpus sono presenti, e i due test girano e passano
(2026-12-07). Restano bloccati solo i criteri live che richiedono infrastruttura
non presente nel checkout.

## Seconda passata — 2026-12-05 (audit read-only)

Campagna di sola lettura sul repository: nessun file di codice è stato modificato.
Le righe dei ticket aperti qui sopra sono state aggiunte dopo aver verificato il
comportamento reale, non solo il risultato di `grep`.

**Misure eseguite** (versioni pinnate nel `Makefile`):

- `go vet ./...` nei quattro moduli: pulito (`renderinggen`, `queue`,
  `objectstore`, `contentaddress`).
- `deadcode -test`: `renderinggen` e `objectstore` puliti; `queue` riporta solo
  `client/...`, che è l'allowlist cross-modulo documentata nel target
  `deadcode-queue` (il worker importa quel client da un altro modulo).
- `gocyclo -over 20` / `gocognit -over 25`: il primo posto è
  `materializeCumulativeSnapshotChains` (53 / 122), poi i validatori del
  catalogo motion e `schemaval` (già tracciati in
  `docs/tickets/render-audit-2026-12-03/MEASUREMENTS.md`).
- `go test ./internal/architecture/...`: verde; baseline di ratchet e gate di
  conformità coerenti con `CONFORMANCE.md`.

**Aree controllate senza finding** (per evitare che la prossima passata le
ripeta):

- **Errori inghiottiti:** i restanti `_ =` sono chiusure di body/response e
  cleanup documentati (`staging_client.go:186-188`, `workspace.go:532-542`,
  `health.go:117`); nessun errore critico degradato in silenzio oltre ai casi
  già coperti da P0-2 e P3-3. Il caso `DefaultRegistry` è P2-16 perché l'errore
  viene scartato *prima* di diventare un fallback nil.
- **Cache e allowlist stale:**   `patternCache` (`schemaval.go:68-78`) è bounded
  dal surface dei contratti (usato solo dai test, non da input di job); le
  tabelle alias legacy hanno un census con date di ritiro future
  (`docs/operations/legacy-alias-census.md`), nessuna scaduta.
- **Config/env:** i default vivono in un solo posto (`config_defaults.go`) e i
  profili YAML divergono solo per valori intenzionali; l'unica incoerenza è la
  prosa di P2-15.
- **Lane/daemon:** `LimitConcurrency`/`DaemonPool` usano un semaforo per lane e
  un contatore atomico, non un lock globale; il costo di attesa è già esposto
  come `renderinggen_worker_lane_wait_seconds`.

