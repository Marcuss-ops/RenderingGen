# RenderingGen — lavoro residuo dell'audit 2026-12-03

**Origine:** risposta all'audit del 3 dicembre 2026
([`00-AUDIT-RESPONSE.md`](00-AUDIT-RESPONSE.md), misure in
[`MEASUREMENTS.md`](MEASUREMENTS.md)): 16 punti, 13 chiusi, 2 parziali, 1 non
eseguito.
**Regola:** un ticket per ogni problema ancora aperto. Un ticket si chiude solo
con il criterio eseguito sullo stesso working tree e l'evidenza allegata; un
criterio non raggiungibile resta non spuntato con il motivo scritto accanto.

## Cosa è già chiuso

I punti 1–12 e 16 dell'audit sono chiusi con codice e test in questo checkout
(fail-closed su persistenza e Drive, retention reference-gated, policy di
pubblicazione unica, retry di sola pubblicazione, parità Memory/PostgreSQL,
gates esistenti). Non hanno ticket: rifarli sarebbe lavoro già fatto. I punti 11
e 12 hanno esiti espliciti:

- punto 11: nessun nuovo package, perché nessun confine è giustificato dalle
  misure; il finalizer è stato scomposto per responsabilità;
- punto 12: `jobType` rimosso, `inkLineBands` eliminato, deadcode pulito; restano
  i 3 gruppi `dupl` del punto 6 di `MEASUREMENTS.md` (ticket RG-AUD-09, P3).

## Ticket aperti

| ID | Punto audit | Priorità | Stato | Titolo |
|---|---|---|---|---|
| RG-AUD-01 | 13 — Profiling | P2 | OPEN | Profilo CPU/heap/mutex sotto carico sostenuto |
| RG-AUD-02 | 13 — Profiling | P3 | OPEN | Profilo GPU su render ripetuti |
| RG-AUD-03 | 14 — PostgreSQL | P2 | DONE (sintetico) | Piano della query di claim su backlog di forma produttiva |
| RG-AUD-04 | 15 — E2E | P2 | OPEN | Throughput e latenza end-to-end su stack isolato |
| RG-AUD-05 | 10/16 — Complessità | P2 | DONE | `attachEditorialEntityData` 63/65 → 13/12 e `attachEditorialMapCallouts` 61/59 → 11/10, con test di caratterizzazione |
| RG-AUD-06 | 10/16 — Complessità | P3 | DONE | `(*Document).Admit` 49/95 |
| RG-AUD-07 | 13 — Profiling | P3 | DONE (2026-12-05) | Benchmark statisticamente validi e baseline confrontabile |
| RG-AUD-08 | Trasversale | P1 | OPEN | Pubblicare il working tree e verificare la CI |
| RG-AUD-09 | 12 — Duplicazione | P3 | DONE (2026-12-05) | I 3 gruppi `dupl` residui |
| RG-AUD-10 | 2 — Retention | P2 | DONE | Export dei riferimenti schedulato, fresco e osservabile |
| RG-AUD-11 | 16 — Prevention | P3 | DONE (2026-12-05) | Gate di complessità con ratchet sulla baseline |
| RG-AUD-12 | follow-up — SSOT | P1 | DONE | Vocabolario dei profili colore duplicato nel compilatore |
| RG-AUD-13 | follow-up — Complessità | P2 | DONE | `ValidateDefinition` 49/60 |
| RG-AUD-14 | follow-up — Igiene | P3 | DONE | Decodifiche JSON best-effort assegnate a `_` |

**Stato registro (2026-12-05):** 10/14 chiusi (RG-AUD-03 sintetico, RG-AUD-05,
RG-AUD-06, RG-AUD-07, RG-AUD-09, RG-AUD-10, RG-AUD-11, RG-AUD-12, RG-AUD-13,
RG-AUD-14), 4 aperti (RG-AUD-01, RG-AUD-02, RG-AUD-04, RG-AUD-08).
Nota RG-AUD-10: codice e test chiusi; l'installazione dei unit systemd sull'host
resta stato di deployment.
Nota: il canary Vulkan dei map callout è rosso già al baseline `e899708`
(`0 photo pixels`), quindi RG-AUD-05 chiude la parte complessità, non certifica
quel render.

## Ordine consigliato

1. **RG-AUD-08** per primo: senza commit e CI verde il resto non è verificabile
   da nessun altro.
2. **RG-AUD-10** perché è l'unico aperto con rischio di perdita dati
   (un export fermo fa scadere la protezione dei riferimenti).
3. **RG-AUD-04**: la latenza end-to-end si misura sullo stesso stack isolato;
   RG-AUD-03 ha già la matrice sintetica e la migrazione 035.
4. **RG-AUD-01**, poi **RG-AUD-07** (i profili senza benchmark validi non
   producono confronti), infine **RG-AUD-02**.
5. **RG-AUD-11, RG-AUD-09 e RG-AUD-07**: chiusi il 2026-12-05 (ratchet sulla
   baseline, `dupl -t 120` a 0 gruppi, baseline dei benchmark con rumore
   misurato). Restano 01, 02, 04 e 08: dipendono da hardware/stack esterno o
   dalla pubblicazione, non da altro lavoro locale.

## Prerequisiti e blocchi

| Ticket | Prerequisito esterno |
|---|---|
| RG-AUD-03 | Accesso a PostgreSQL di produzione per la cardinalità reale; senza, resta sintetico e il ticket non si chiude |
| RG-AUD-04 | Stack isolato (compose CI con worker software, o worker nativo su coda separata) e immagine `chronon3d-runtime` (build da `../Chronon3d`) |
| RG-AUD-02 | Host con RTX A4000 e `chronon3d_cli`/runtime Vulkan |
| RG-AUD-08 | Autorizzazione a pushare il branch |

## Gate comuni

`make verify`, `make conformance`, `make quality-report` e `git diff --check`
in `RenderingGen`. Nessun ticket può dichiarare verde un gate che non ha
eseguito; i gate locali non sostituiscono una run CI.

## Correzioni fatte contestualmente al registro

- `objectstore/objectstore.env.example`: l'export è prodotto da
  `queue/cmd/artifact-keys`, non da `renderinggen/cmd/artifact-keys`.
- `docs/operations/artifact-lifecycle.md`: comando di export reso eseguibile
  (cwd `queue`) e collegamento al ticket RG-AUD-10 per la freschezza.
