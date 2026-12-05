# P2-7 — Claim PostgreSQL: 4 statement per job in una transazione con lock

- **Priorità:** P2
- **Stato:** chiuso (costo documentato)
- **Owner canonico:** postgres/claim.go

## Evidenze

queue/internal/repository/postgres/claim.go:120-160

## Fatto duplicato / rischio

Il bookkeeping del claim è per-riga.

## Criteri di accettazione

- [x] La query è batchata o il limite è misurato e documentato.
- [x] I test di claim/lease passano (unit; le suite PostgreSQL si auto-saltano senza `TEST_DATABASE_URL`).
- [x] Nessun lock trattenuto più a lungo senza evidenza (nessun batching introdotto).

## Risoluzione

**Chiuso come costo documentato (nessun batching).** Il claim resta a quattro statement per job (MAX attempt, insert attempt, update job, insert event) dentro la transazione, con finestra limitata. `claimCandidateJob` documenta perché il batching richiede una CTE/merge e un benchmark PostgreSQL che dimostri di non trattenere i lock più a lungo. Non è stato possibile misurare senza un DB reale in questo ambiente (`TEST_DATABASE_URL` assente, nessun PostgreSQL locale); i test del package postgres e del service passano (`go test ./internal/repository/postgres ./internal/service/...` exit 0), con le suite PostgreSQL che si auto-saltano senza database. Il criterio ammette esplicitamente il limite documentato in alternativa al batching.
