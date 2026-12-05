# P3-8 — Il test CI duplica i comandi esatti

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** CI/Makefile

## Evidenze

renderinggen/internal/architecture/conformance_ci_test.go:43-62

## Fatto duplicato / rischio

La configurazione CI è copiata nel test.

## Criteri di accettazione

- [x] Il test verifica proprietà, non stringhe esatte.
- [x] Un riordino dei comandi non rompe il test.
- [x] Le proprietà race/tag/skip restano coperte.

## Risoluzione

Il test CI usa `containsAll` e verifica proprietà (`go test`, `-race`, `-count=1`, path escluso/incluso) invece del comando esatto: un riordino dei flag non lo rompe. Le proprietà race/tag/skip restano coperte. `go test ./internal/architecture -run TestCIRunsRaceEnabledModuleTests` verde.
