# RG-AUD-04 — Throughput e latenza end-to-end su stack isolato

- **Stato:** OPEN
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 15 (non eseguito)

## Evidenza

`infra/e2e/run-golden-overlay.sh` copre l'intera catena (submit → claim →
materialize → Chronon → store → completed → verify → replay idempotente), ma:

- richiede il worker RenderingGen nativo e **muta la coda/objectstore vivi**;
- su questo host la coda è attiva e il servizio RenderingGen è spento;
- avviarlo gli farebbe prendere job non correlati.

Non esiste un worker/dataset isolato in questo checkout. L'unico numero
end-to-end registrato è il canary da 9,24 s di RG-AUD-02: non è throughput.

## Perché è un problema

Tutte le misure di questa campagna sono di unità o di singolo job. Non sappiamo
quanti job/secondo regge lo stack, né la distribuzione claim→complete, né
quanto costa un retry di sola pubblicazione — che è il comportamento nuovo
introdotto dal punto 7 dell'audit. Senza questi numeri non si può dimensionare
il pool né dichiarare una regressione.

## Criteri di accettazione

- [ ] Stack **isolato**: Postgres dedicato (container/database separato),
      objectstore, coda e worker propri, su porte e project name distinti; la
      coda viva non è raggiungibile dalla configurazione usata. Comando e
      variabili nel ticket.
- [ ] Almeno **100 job** della classe golden (stesso payload canonico, ID
      distinti o idempotenti secondo il caso) inviati a regime controllato.
- [ ] Metriche: submit→claim, claim→complete (p50/p95/p99), job/minuto,
      percentuale di fallimenti, e configurazione worker registrata
      (`gpu_lanes`, `pipeline_workers`).
- [ ] Costo del retry di sola pubblicazione: almeno un job con pubblicazione
      fallita una volta e ripresa da `rendered`, con latenza aggiuntiva
      misurata rispetto al percorso senza retry.
- [ ] Replay idempotente: reinvio dello stesso payload → stesso hash, nessun
      nuovo render, `attempt_count` ed eventi invariati.
- [ ] Ripetibilità: due run con varianza dichiarata, oppure motivo scritto se
      la varianza non è controllabile.
- [ ] Script e dati grezzi (CSV/JSON) in `docs/evidence/render-audit-20261203/`;
      il ticket dichiara backend (GPU nativa o software) e non generalizza a
      produzione.

## Verifica

```sh
# stack isolato: project name e porte dedicate
docker compose -p renderinggen-audit -f infra/docker/docker-compose.ci.yaml up -d
# harness di invio e raccolta (da aggiungere con il ticket)
```

## Blocchi

- L'immagine `chronon3d-runtime` non è presente localmente
  (`make golden-e2e-runtime` la costruisce da `../Chronon3d`, se il checkout
  esiste).
- Con backend software il numero non è rappresentativo della GPU: va etichettato
  come tale.
