# P2-8 — Il pin del backend pubblicato salta in CI

- **Priorità:** P2
- **Stato:** bloccato
- **Owner canonico:** PipelineGen cliprender + worker

## Evidenze

renderinggen/internal/processor/published_backend_contract_test.go:39-50

## Fatto duplicato / rischio

L'enum cross-repo è copiato nel worker e il pin non gira nella CI standalone.

## Criteri di accettazione

- [ ] Il pin gira in un job con il sibling o su una fixture vendored.
- [ ] Uno skip non è l'unica prova.
- [ ] Un rename rompe la build/test.

## Risoluzione

**Bloccato.** Il test richiede il checkout sibling PipelineGen; in questo repository salta per costruzione. Una fixture vendored sarebbe una seconda copia dell'enum e non proverebbe il pin. Serve un job CI con il sibling o un contratto pubblicato/versionato.
