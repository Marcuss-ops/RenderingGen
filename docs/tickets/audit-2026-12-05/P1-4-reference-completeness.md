# P1-4 — La completezza del reference set è una lista manuale di 13 colonne

- **Priorità:** P1
- **Stato:** risolto
- **Owner canonico:** schema coda + gate di completezza

## Evidenze

queue/cmd/artifact-keys/main.go:190-218; queue/internal/migrate/*

## Fatto duplicato / rischio

Le colonne che contengono content address sono note allo schema e ricopiate nella query.

## Criteri di accettazione

- [x] Un test scansiona le migration e verifica le colonne hash/storage.
- [x] Una nuova colonna non coperta fa fallire il test.
- [x] L'allowlist dei falsi positivi è recensita.

## Risoluzione

Le colonne reference sono ora una dichiarazione unica (`referenceColumn`) in `queue/cmd/artifact-keys/main.go`; `buildReferenceQuery` genera la query e `TestReferenceColumnsMatchMigrations` scansiona le migration embedded: una nuova colonna hash/storage non dichiarata fa fallire il test. `TestLedgerReferenceQueryProjectsEveryColumn` verifica che la query progetti ogni colonna dichiarata. L'allowlist dei falsi positivi è recensita nel test.
