# P2-5 — `Service.SubmitBatch` è morto

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** queue/internal/service

## Evidenze

queue/internal/service/service.go:84; Makefile:161

## Fatto duplicato / rischio

Un metodo interno morto è tenuto vivo da una allowlist.

## Criteri di accettazione

- [x] Il metodo è eliminato.
- [x] La voce allowlist è eliminata.
- [x] `deadcode` resta pulito.

## Risoluzione

`Service.SubmitBatch` eliminato; l'allowlist deadcode è ora `^client/`. `make deadcode-queue` esce 0.
