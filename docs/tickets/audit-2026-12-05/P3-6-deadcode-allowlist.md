# P3-6 — Allowlist deadcode con alternative stale

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** Makefile / ledger eccezioni

## Evidenze

Makefile:161

## Fatto duplicato / rischio

Le alternative `States|AttemptStatuses|...` non corrispondono più a simboli morti.

## Criteri di accettazione

- [x] Le entry stale sono rimosse.
- [x] Ogni eccezione ha owner, motivo e scadenza.
- [x] `make deadcode` resta verde.

## Risoluzione

Allowlist ridotta a `^client/`: il client è l'API cross-modulo e i suoi simboli sono l'unica famiglia non raggiungibile internamente. `make deadcode-queue` esce 0.
