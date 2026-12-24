# [P2] Duplicated `slugify` in the two map demo commands

Stato: DONE

## Evidenza fattuale

- `renderinggen/cmd/modernmap-demo/main.go:135` definiva `slugify` con una
  regola (sostituisce solo `'_'`, `'-'`, `':'`, `'/'`, spazio, poi comprime i
  dash e usa fallback `place`).
- `renderinggen/cmd/editorial-map/main.go:228` definiva un secondo `slugify`
  con una regola diversa (ogni carattere non alfanumerico diventa dash).
- Nessun test copriva una delle due regole, quindi le differenze potevano
  divergere silenziosamente nei nomi di file/plan id.

## Soluzione applicata

1. `renderinggen/internal/cli/slug.go`: owner unico `cli.Slugify`, con la
   regola canonica "ogni non alfanumerico → dash singolo, trim dei dash".
2. `renderinggen/internal/cli/slug_test.go`: casi `New York`, spazi, `:`,
   `_`, apostrofo, soli dash.
3. `renderinggen/cmd/modernmap-demo/main.go` e
   `renderinggen/cmd/editorial-map/main.go`: usano `cli.Slugify`; il demo map
   mantiene il fallback `place` quando lo slug è vuoto.
4. `renderinggen/internal/architecture/duplicate_helpers_test.go`:
   `TestCLISlugifyHasOneOwner` fallisce se ricompare un `func slugify(` nei
   comandi.

## Test e verifica

- `go test ./internal/cli/ ./internal/architecture/`
- `go build ./...` in `renderinggen`
- `python3 ../scripts/complexity_gate.py`

## Criterio di chiusura

Un solo `cli.Slugify` in repository; nessun comando può reintrodurre la propria
copia senza far fallire il gate architetturale.
