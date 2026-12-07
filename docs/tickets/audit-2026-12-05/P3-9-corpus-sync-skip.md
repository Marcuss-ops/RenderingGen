# P3-9 — Il test di sync del corpus salta senza sibling

- **Priorità:** P3
- **Stato:** risolto (2026-12-07)
- **Owner canonico:** workspace contracts

## Evidenze

contracts/overlay-v2; renderinggen/internal/architecture/contract_corpus_sync_test.go

## Fatto duplicato / rischio

Il corpus upstream e la copia vendored possono divergere nella CI standalone.

## Criteri di accettazione

- [x] Il sync gira nel workspace CI.
- [x] Il test ermetico sui digest resta.
- [x] Lo skip standalone è documentato.

## Risoluzione

**Risolto nel workspace multi-repo.** Con il sibling `refactored/` e la
cartella `contracts/` del workspace presenti, il test non salta più e confronta
byte per byte il corpus vendored con la sorgente:

```
go test ./internal/overlay/ -run TestContractCorpusMatchesWorkspaceSources -v
--- PASS: TestContractCorpusMatchesWorkspaceSources (0.05s)
```

Il test ermetico sui digest resta invariato per il checkout standalone, e lo
skip dichiara esplicitamente l'assenza del workspace. Nessuna fixture è stata
riscritta: il confronto usa i file reali del corpus.
