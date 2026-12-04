# RG-AUD-03 — claim query: decisione e alternative misurate

- **Data:** 2026-12-03
- **Ambiente:** PostgreSQL 18.6 (container locale `pipelinegen-postgres-test`),
  database dedicato `test_renderinggen_claimbench`
- **Generatore:** `queue/scripts/claimbench` (mix parametrico documentato
  nell'header del comando)
- **Evidenza grezza:** [`claim-matrix.md`](claim-matrix.md)

## Dataset

| righe base | plain pending | children | deferred | gpu_only | rendered | claimable senza GPU | totali |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 10.000 | 6.500 | 1.000 | 500 | 1.000 | 500 | 7.000 | 10.000 |
| 100.000 | 65.000 | 10.000 | 5.000 | 10.000 | 5.000 | 70.000 | 100.000 |
| 1.000.000 | 650.000 | 100.000 | 50.000 | 100.000 | 50.000 | 700.000 | 1.000.000 |

Il mix (5% anchor, 10% figli, 5% deferred, 10% `gpu_only`, 5% rendered, 65%
pending) è un'**assunzione dichiarata**, non una misura di produzione. Il
generatore spegne il trigger di notifica durante l'insert bulk: un milione di
`NOTIFY` misurerebbe il trigger, non il claim.

## Query misurata (baseline, la stessa di `claim.go`)

`loadClaimCandidates` con `$1 = now()`, `$2 = 1`, `$3 = 'gpu_only'`,
`$4 = false`:

```sql
SELECT id, job_type, publication_policy, daemon_admission_wait_ms,
       job_schema, job_schema_version, render_plan, input_manifest,
       attempt_count, lease_generation, queued_at, artifact_id,
       parent_job_id, chunk_index, frame_range, execution_policy
FROM render_jobs
WHERE state IN ('pending', 'rendered')
  AND (not_before IS NULL OR not_before <= now())
  AND (execution_policy <> 'gpu_only' OR false)
  AND NOT EXISTS (
      SELECT 1 FROM render_jobs AS child
      WHERE child.parent_job_id = render_jobs.id)
ORDER BY queued_at ASC
FOR UPDATE SKIP LOCKED
LIMIT 1
```

Per la matrice `EXPLAIN` la proiezione è ridotta a `id`: le colonne non
contribuiscono al piano e la semantica di selezione è identica.

## Misure (LIMIT 1, parametri inlinati, `workerProvesGPU=false`)

| righe | baseline | ordine `(queued_at)` | parziale stati | parziale `(state, queued_at)` | `UNION ALL` |
|---:|---:|---:|---:|---:|---:|
| 10.000 | 11,72 ms | 0,14 ms | 0,16 ms | 20,50 ms | 10,50 ms |
| 100.000 | 203,25 ms | 0,17 ms | 0,15 ms | 185,49 ms | 159,91 ms |
| 1.000.000 | **4060,38 ms** | 0,51 ms | **0,23 ms** | 2695,16 ms | 1257,16 ms |

Una esecuzione per scenario. La baseline varia con lo stato della cache
(2,3–4,1 s a 1M in run successivi); l'indice resta sotto il millisecondo e
legge 22–32 blocchi condivisi contro 1,9k–188k della baseline.

Piano con l'indice vincente:

```text
Limit
  -> LockRows
       -> Nested Loop
            -> Index Scan using render_jobs_claim_order_idx
            -> Bitmap Heap Scan on render_jobs child
                 -> Bitmap Index Scan on idx_render_jobs_parent_chunk
```

## Decisione

**Accettato:** indice parziale

```sql
CREATE INDEX render_jobs_claim_order_idx
    ON render_jobs (queued_at)
    WHERE state IN ('pending', 'rendered');
```

(migrazione `queue/migrations/035_render_job_claim_order_index.sql`).

Motivi:

1. Serve la `ORDER BY queued_at` globale che nessun indice esistente poteva
   dare: `render_jobs_claim_due_idx (state, not_before, queued_at)` ha `state`
   come prima colonna e il claim accetta due stati.
2. Non cambia il predicato né la semantica del claim (stati, GPU-only,
   anti-join dei padri): il piano cambia solo per l'access path.
3. Il predicato parziale è testo della query, non un parametro: il planner lo
   implica sempre, anche per il worker che prova la GPU (`$4=true`).
4. Le righe terminali escono dall'indice, quindi l'indice segue il backlog e
   non la storia.

## Alternative rifiutate

| Alternativa | Misura | Motivo del rifiuto |
|---|---|---|
| `(queued_at)` pieno | 0,14–0,51 ms | Stesse prestazioni, indice più grande e mantenuto anche per la storia terminale. |
| `(state, queued_at) WHERE not_before IS NULL` | 185 ms @100k | Non scelto dal planner: non produce l'ordine globale con due stati. |
| `UNION ALL` dei due rami | 1257 ms @1M (sola selezione) | Non può portare `FOR UPDATE`; più lento della scansione ordinata. |
| Parziale su `execution_policy <> 'gpu_only'` | 0,14–0,22 ms con `$4=false` | Non implicato quando `$4=true`: inutilizzabile dai worker GPU. |
| `render_jobs_claim_due_idx` esistente | 0,11–0,40 ms solo ramo scheduled | Utile al ramo deferred, non al claim principale. |

## Costo di scrittura

| Voce | Valore |
|---|---|
| Build su 1M righe | 0,73 s |
| Dimensione indice | 8,8 MB |
| Insert 10k righe senza/con indice | 361 ms / 290 ms (varianza, nessuna regressione) |
| Update 10k righe pending→completed senza/con indice | 1120 ms / 754 ms (varianza, nessuna regressione) |

## Limite dichiarato

La cardinalità e il mix di produzione non erano disponibili. La matrice è
sintetica; il criterio «accesso al PostgreSQL di produzione» del ticket resta
non raggiunto e non viene dichiarato come eseguito. La decisione è comunque
robusta al mix: il costo della baseline cresce con l'intero backlog claimable,
quello dell'indice con il numero di candidati filtrati prima del primo
claimable (5% anchor + 15% deferred/gpu_only nel mix misurato).
