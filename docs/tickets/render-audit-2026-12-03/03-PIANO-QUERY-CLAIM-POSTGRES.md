# RG-AUD-03 — Piano della query di claim su backlog di forma produttiva

- **Stato:** OPEN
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

- [ ] Generatore di dataset versionato (`scripts/` o `testdata/`) con mix
      parametrizzato: percentuale di `not_before` futuri, `gpu_only`, padri,
      figli, `rendered`, dispersione di `queued_at`. I rapporti usati sono
      giustificati con dati di produzione o dichiarati come assunzione.
- [ ] Matrice `EXPLAIN (ANALYZE, BUFFERS)` per **10k / 100k / 1M** righe (o la
      cardinalità massima ottenibile), con tabella: tempo, nodo principale,
      righe lette, buffer.
- [ ] Almeno **due alternative misurate** oltre alla query attuale:
      1. indice parziale ordinato per il caso comune
         (`... WHERE not_before IS NULL AND state IN (...)`) oppure
         `(state, queued_at) WHERE not_before IS NULL`;
      2. `UNION ALL` dei rami «due subito» e «non ancora due», ciascuno con il
         proprio `LIMIT`.
      Per ogni alternativa: piano, tempo, e motivo di accettazione/rifiuto.
- [ ] Se un indice vince: migrazione con nota di rollback e misura del costo in
      scrittura (insert/update del claim, bloat); se nessuna vince: nessuna
      migrazione e il ticket registra il perché con i numeri.
- [ ] Verifica dell'anti-join sui figli a cardinalità alta:
      `idx_render_jobs_parent_chunk` resta sufficiente o serve altro?
- [ ] Evidenza (SQL esatto, script, output) in
      `docs/evidence/render-audit-20261203/`.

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
