# P1-1 — Il path `-gc` ignora `Pinned`, lo sweep no

- **Priorità:** P1
- **Stato:** risolto
- **Owner canonico:** objectstore/internal/store (un solo motore)

## Evidenze

objectstore/internal/store/gc.go:35-52,147-160; retention.go:62,213; cmd/objectstore/main.go:191,336-341; docs/operations/artifact-lifecycle.md:96-111

## Fatto duplicato / rischio

La policy di cancellazione è definita due volte, con regole diverse.

## Criteri di accettazione

- [x] `GCOptions` porta `Pinned` e il path CLI lo carica.
- [x] Un test prova che un oggetto pinned sopravvive a `-gc -delete`.
- [x] La doc descrive l'unica policy.

## Risoluzione

Aggiunto `Pinned` a `GCOptions`; il path `-gc` carica `OBJECTSTORE_PINNED_KEYS/FILE` e logga `kept-pinned`; test `TestCollectGarbageKeepsPinned`; doc aggiornata. `go test ./internal/store/...` e `./cmd/objectstore/...` verdi.
