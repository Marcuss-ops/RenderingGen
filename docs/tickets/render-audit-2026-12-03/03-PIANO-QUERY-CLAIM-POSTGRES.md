# RG-AUD-03 — Piano della query di claim su backlog di forma produttiva

- **Stato:** DONE (matrice sintetica; cardinalità di produzione non misurata)
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 14 (parziale)

## Evidenza

`EXPLAIN (ANALYZE, BUFFERS)` sulla query esatta di claim
(`queue/internal/repository/postgres/claim.go`, filtro stato + `not_before` +
`execution_policy` + anti-join sui figli), con **21.000 righe tutte
claimable**, 500 parent e 500 figli:

```text
Limit
  -> LockRows
       -> Sort (quicksort, 3216 kB)
            -> Hash Right Anti Join
                 -> Bitmap Heap Scan on render_jobs child
                      -> Bitmap Index Scan on idx_render_jobs_parent_chunk
                 -> Hash (21,000 rows)
                      -> Seq Scan on render_jobs
Execution Time: 55.373 ms
```

L'indice `render_jobs_claim_due_idx (state, not_before, queued_at)` **non**
viene scelto. Il costo è O(backlog) per ogni claim e il claim gira a ogni poll
di ogni worker.

## Perché è un problema

55 ms su 21k righe sintetiche non dice cosa succede con un backlog reale fatto
di job misti: alcuni `not_before` nel futuro (non claimable), alcuni `gpu_only`
(non claimable da worker senza GPU), padri esclusi dall'anti-join, righe
`rendered` da riprendere. Un mix tutto-claimable è il caso peggiore per la
selettività ma anche il meno realistico. Senza una matrice di cardinalità non
si può decidere se serve un indice parziale, una `UNION ALL` o nulla; e non si
può escludere che il claim degradi linearmente con la coda.

## Criteri di accettazione

- [x] Generatore di dataset versionato (`scripts/` o `testdata/`) con mix
      parametrizzato: percentuale di `not_before` futuri, `gpu_only`, padri,
      figli, `rendered`, dispersione di `queued_at`. I rapporti usati sono
      giustificati con dati di produzione o dichiarati come assunzione.
      → `queue/scripts/claimbench/main.go`; mix dichiarato nell'header e
      verificato nella tabella «Dataset shape» del report.
- [x] Matrice `EXPLAIN (ANALYZE, BUFFERS)` per **10k / 100k / 1M** righe (o la
      cardinalità massima ottenibile), con tabella: tempo, nodo principale,
      righe lette, buffer.
      → `docs/evidence/render-audit-20261203/claim-matrix.md`.
- [x] Almeno **due alternative misurate** oltre alla query attuale:
      1. indice parziale ordinato per il caso comune
         (`... WHERE not_before IS NULL AND state IN (...)`) oppure
         `(state, queued_at) WHERE not_before IS NULL`;
      2. `UNION ALL` dei rami «due subito» e «non ancora due», ciascuno con il
         proprio `LIMIT`.
      Per ogni alternativa: piano, tempo, e motivo di accettazione/rifiuto.
      → sei alternative misurate (due indici parziali sul ramo due-ora, indice
      scheduled, indice pieno `(queued_at)`, indice claimable, `UNION ALL`).
- [x] Se un indice vince: migrazione con nota di rollback e misura del costo in
      scrittura (insert/update del claim, bloat); se nessuna vince: nessuna
      migrazione e il ticket registra il perché con i numeri.
      → migrazione `035_render_job_claim_order_index.sql`; build 0,73 s e
      8,8 MB su 1M righe; nessuna regressione di insert/update oltre la
      varianza.
- [x] Verifica dell'anti-join sui figli a cardinalità alta:
      `idx_render_jobs_parent_chunk` resta sufficiente o serve altro?
      → sufficiente: il piano con l'indice è un Nested Loop che usa
      `idx_render_jobs_parent_chunk` per il probe dei figli, ~0,2 ms a 1M.
- [x] Evidenza (SQL esatto, script, output) in
      `docs/evidence/render-audit-20261203/`.
      → `claim-matrix.md` + `claim-decision.md`.

## Esito (2026-12-03)

| righe | baseline | indice ordine | piano con indice |
|---:|---:|---:|---|
| 10.000 | 11,72 ms | 0,16 ms | `Limit -> LockRows -> Nested Loop -> Index Scan` |
| 100.000 | 203,25 ms | 0,15 ms | idem |
| 1.000.000 | 4060,38 ms | 0,23 ms | idem |

Una esecuzione per scenario: la baseline varia con lo stato della cache
(2,3–4,1 s a 1M in run successivi), l'indice resta sotto il millisecondo.

Vince un indice **parziale** `(queued_at) WHERE state IN ('pending','rendered')`:
serve la `ORDER BY` globale senza cambiare il predicato, e le righe terminali
escono dall'indice. Il predicato è testo della query, quindi il planner lo
implica anche per il worker che prova la GPU (`$4=true`).

Alternative rifiutate: `(queued_at)` pieno (stesse prestazioni, indice più
grande); `(state, queued_at) WHERE not_before IS NULL` (non usato, 185 ms a
100k); `UNION ALL` dei due rami (1257 ms a 1M, sola selezione, e non può portare
`FOR UPDATE`); parziale su `execution_policy` (non implicato con `$4=true`).

**Limite dichiarato:** la cardinalità di produzione non era disponibile. La
matrice è sintetica e il mix è un'assunzione esplicita; il criterio «accesso al
PostgreSQL di produzione» resta non raggiunto e non viene dichiarato come
eseguito. Il costo della baseline cresce con l'intero backlog claimable, quello
dell'indice con i soli candidati filtrati prima del primo claimable.

## Non obiettivi

- Nessun cambio di schema senza un piano misurato che lo giustifichi.
- Nessuna modifica alla semantica del claim (stati claimable, GPU-only,
  anti-join dei padri).

## Verifica

```sh
TEST_DATABASE_URL='postgres://…/test_renderinggen?sslmode=disable' \
  RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1 \
  go test -count=1 ./internal/repository/postgres
```

## Blocchi

La cardinalità di produzione richiede accesso al PostgreSQL di produzione. Senza
quell'accesso il ticket può produrre la matrice sintetica ma **non chiudersi**:
va scritto nel ticket quale dataset è stato usato.
