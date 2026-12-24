# [P2] Helper numerici/stringa duplicati con bug di precisione (`minInt64` via float64)

Stato: DONE
Priorità: P2
Categoria: Code duplication, Semantic drift, Precision bug latente

## Evidenza fattuale

### a) `minInt64` converte int64 → float64 (precision loss oltre 2^53)

`renderinggen/internal/overlay/map_fx.go:349-351`:

```go
func minInt64(a, b int64) int64 {
	return int64(math.Min(float64(a), float64(b)))
}
```

`float64` ha 53 bit di mantissa: per valori `|v| > 2^53` due interi distinti
collidono. Oggi i call-site (`map_fx.go:136,144,148`) passano costanti piccole
(2, 14, 4), quindi il bug non si manifesta; ma la funzione è un helper di
pacchetto riusabile che restituirebbe silenziosamente un valore sbagliato se
chiamato su timestamp o frame grandi. Inoltre Go 1.25 (vedi `go.work`) ha il
builtin `min` già usato altrove nel repo (`image_motion_inventory.go:328`,
`map_pin_timing.go:73`): l'helper è ridondante.

### b) `maxInt64()` è una funzione per una costante

`renderinggen/internal/overlay/semantic_editorial_compositions.go:797`:

```go
func maxInt64() int64 { return int64(^uint64(0) >> 1) }
```

Equivalente a `math.MaxInt64`, ma come funzione. Collegato al ticket 01 (da
eliminare lì).

### c) `containsString` duplica `slices.Contains` (3 copie)

- `renderinggen/internal/overlay/image_motion_inventory.go:335`
- `renderinggen/internal/artifactdb/mirror_parity_test.go:171`
- `renderinggen/internal/processor/prepare_contract_test.go:72`

Tutte:

```go
func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
```

La libreria standard `slices.Contains` esiste da Go 1.21 ed è già importata in
`renderinggen/internal/motion/motion_values.go`,
`renderinggen/internal/contractschema/contractschema.go`,
`renderinggen/internal/geofeatures/geofeatures.go`. 39 usi nei test di
`overlay` dipendono dalla copia locale.

## Soluzione strutturale

### 1. `map_fx.go`

Eliminare `minInt64` e l'import `"math"` (non usato altrove nel file — verificare
con `grep -n "math\\." renderinggen/internal/overlay/map_fx.go`; attualmente
solo riga 350). Sostituire i tre call-site:

```go
{Frame: min(2, pulse), Value: peak},
pop := min(14, duration)
fade := min(4, pop)
```

(il builtin `min` funziona su `int64` senza conversioni).

### 2. `containsString`

In `image_motion_inventory.go`:

```go
import (
    ...
    "slices"
)

// rimuovere func containsString
```

I 39 usi nei test del package `overlay` possono continuare a funzionare
semplicemente sostituendo `containsString(` con `slices.Contains(` e
aggiungendo `"slices"` agli import dei file test coinvolti, **oppure** — scelta
più economica e senza toccare 11 file di test — definire in un unico file test
di supporto (es. `renderinggen/internal/overlay/contains_test.go`):

```go
package overlay

import "slices"

func containsString(values []string, want string) bool { return slices.Contains(values, want) }
```

Scelta consigliata: spostare `containsString` in un file `_test.go` del package
`overlay` (è usata solo dai test e da `motion_admission.go` in produzione —
quindi in realtà serve ancora in produzione). Quindi:

- tenere `containsString` in produzione una sola volta,
- ma implementarla con `slices.Contains`.

```go
func containsString(values []string, want string) bool { return slices.Contains(values, want) }
```

Per gli altri due package (`artifactdb`, `processor`) il problema è solo nei
test: eliminare le funzioni locali e usare `slices.Contains` nei rispettivi
test (sono pochi usi, verificare con
`grep -c containsString renderinggen/internal/artifactdb/mirror_parity_test.go renderinggen/internal/processor/prepare_contract_test.go`).

### 3. Gate anti-regressione

Estendere `renderinggen/internal/architecture/duplicate_helpers_test.go`:

```go
func TestNoLocalStringMembershipHelper(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if strings.Contains(text, "func containsString(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("string membership must use slices.Contains; local helper in %v", offenders)
	}
}
```

(Se si sceglie di tenere l'unico wrapper di produzione, esentare
`image_motion_inventory.go` e verificare che la sua implementazione sia una riga
`return slices.Contains(...)`.)

Aggiungere anche un test per `minInt64`-free:

```go
func TestNoFloat64IntMinHelper(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if strings.Contains(text, "math.Min(float64(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("integer min must use the builtin min, not float64 conversion: %v", offenders)
	}
}
```

## Verifica

```bash
cd renderinggen
go build ./...
go test ./internal/overlay/ ./internal/artifactdb/ ./internal/processor/ ./internal/architecture/
```

Criterio di chiusura:
`grep -rn "int64(math.Min(float64" renderinggen` vuoto;
`grep -rn "func containsString" renderinggen` restituisce al più il wrapper
basato su `slices.Contains`; nessun test cambia comportamento.
