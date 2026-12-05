# P2-2 — `claimbench` duplica il predicato di claim

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** postgres/claim.go

## Evidenze

queue/scripts/claimbench/main.go:47,90-95; queue/internal/repository/postgres/claim.go:55-75

## Fatto duplicato / rischio

Il benchmark contiene una copia della query di produzione.

## Criteri di accettazione

- [x] Il benchmark usa la query/predicato canonico o lo genera.
- [x] Un cambio al claim non lascia il benchmark indietro.
- [x] Il benchmark continua a girare su un DB test-shaped.

## Risoluzione

Il predicato canonico è `postgres.ClaimPredicateSQL`: la query di produzione e `baselineSQL` in `queue/scripts/claimbench` lo proiettano. `main_test.go` fallisce se il benchmark non contiene il predicato. Verifiche: `go test ./internal/repository/postgres/... ./scripts/claimbench/...` e `make deadcode-queue`.
