# RG-AUD-13 — `ValidateDefinition` 49/60

- **Stato:** DONE
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** analisi 2026-12-03 (follow-up dell'audit)

## Evidenza

`motion.ValidateDefinition` (`renderinggen/internal/motion/types.go`) aveva
cyclomatic 49 e cognitive 60: conteneva il gate dell'identità, il blocco dei map
motion, il blocco del catalogo web, il loop dei track e il loop degli animatori
testuali.

## Correzione

Estratti helper privati nello stesso package, nell'ordine originale:

| Helper | CC / cognitiva |
|---|---:|
| `validateMapRendererMetadata` | 16 / 12 |
| `validateWebCatalogMetadata` | 19 / 15 |
| `validateDefinitionTracks` | 3 / 3 |
| `validateDefinitionTextAnimators` | 5 / 8 |

`ValidateDefinition` conserva l'ordine dei gate e delega: 49/60 → **13/12**.

## Criteri di accettazione

- [x] Caratterizzazione PRIMA della modifica: `types_validate_test.go` asserisce
      il messaggio **esatto** di 14 rifiuti e accetta una definizione minima.
- [x] Nessun cambio di API esportata, nessun package nuovo.
- [x] `go test ./internal/motion` verde.
- [x] `MEASUREMENTS.md` §5 aggiornato (le due funzioni nominate escono dalla
      tabella dei peggiori; i due nuovi helper sopra 10 sono registrati).

## Verifica

```sh
cd renderinggen
go test ./internal/motion -count=1
gocyclo -over 10 internal/motion/types.go
gocognit -over 10 internal/motion/types.go
```
