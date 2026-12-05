# P0-1 — Il set di riferimento wide non è il default e la doc usa quello stretto

- **Priorità:** P0
- **Stato:** risolto
- **Owner canonico:** queue/cmd/artifact-keys (default unico) + doc come proiezione

## Evidenze

queue/cmd/artifact-keys/main.go:43,172-218; docs/operations/artifact-lifecycle.md:80-84; infra/systemd/renderinggen-artifact-keys-wrapper.sh:9-15,56

## Fatto duplicato / rischio

La completezza del reference set è definita dal default CLI, dal flag del wrapper e dalla procedura operativa.

## Criteri di accettazione

- [x] Il default di `artifact-keys` è `ledger`; `renderinggen` resta solo esplicito.
- [x] La procedura operativa usa `-scope ledger` o il wrapper.
- [x] Un test pinna il default e il comando documentato.

## Risoluzione

Default portato a `ledger`; `renderinggen` resta solo esplicito e diagnostico. La doc operativa usa `-scope ledger`. Aggiunto `TestDefaultScopeIsLedger`; `go test ./cmd/artifact-keys/...` verde.
