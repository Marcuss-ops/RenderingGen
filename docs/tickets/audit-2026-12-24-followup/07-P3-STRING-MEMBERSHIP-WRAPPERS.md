# [P3] Residual local string-membership wrappers

Stato: DONE

## Evidenza fattuale

Dopo il ticket 03 restavano due wrapper locali che duplicavano
`slices.Contains`:

- `renderinggen/internal/motion/motion_values.go:94` `containsMotionString`,
  usato da 5 file di produzione e 1 test.
- `renderinggen/internal/geofeatures/geofeatures.go:617` `contains`, usato in
  tre punti del package.

Sono una seconda voce per la stessa operazione e impediscono al gate
anti-duplicazione di riconoscere la regola unica.

## Soluzione applicata

1. Sostituiti tutti gli usi di `containsMotionString(` con `slices.Contains(`
   e rimosso il wrapper; aggiunto l'import `slices` dove necessario.
2. Sostituiti gli usi di `contains(` in `geofeatures` con `slices.Contains(`
   e rimosso il wrapper.
3. Gate esistente `TestNoLocalStringMembershipHelper` continua a sorvegliare
   eventuali nuove copie.

## Test e verifica

- `go test ./internal/motion/ ./internal/geofeatures/`
- `go test ./internal/architecture/`
- `go build ./...` in `renderinggen`

## Criterio di chiusura

Nessun wrapper locale di membership su `[]string` in produzione nei package
toccati; il codice usa direttamente `slices.Contains`.
