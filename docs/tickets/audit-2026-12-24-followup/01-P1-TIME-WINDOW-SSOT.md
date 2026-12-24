# [P1] Microsecond-window validation duplicata in 5 file (SSOT / primitive obsession)

Stato: DONE
Priorità: P1
Categoria: SSOT violation, Knowledge duplication, Primitive obsession, Change amplification

## Evidenza fattuale

La stessa regola di dominio — "uno span in microsecondi è valido se
`start >= 0 && duration > 0 && start <= MaxInt64 - duration`" — è reimplementata
a mano in cinque file, con tre sintassi diverse:

| File:riga | Snippet |
|---|---|
| `renderinggen/internal/overlay/semantic_editorial_compositions.go:220-222` | `StartUS < 0 \|\| DurationUS <= 0 \|\| StartUS > maxInt64()-DurationUS` |
| `renderinggen/internal/overlay/semantic_editorial_compositions.go:294` | `member.StartUS > maxInt64()-member.DurationUS` |
| `renderinggen/internal/overlay/semantic_editorial_compositions.go:425,663,687,698` | idem con variabili locali |
| `renderinggen/internal/overlay/semantic_editorial_compositions.go:797` | `func maxInt64() int64 { return int64(^uint64(0) >> 1) }` |
| `renderinggen/internal/overlay/semantic_editorial_chain_attachments.go:72` | `segment.StartUS > maxInt64()-segment.DurationUS` |
| `renderinggen/internal/overlay/chain_compile.go:117` | `seg.StartUS > int64(^uint64(0)>>1)-seg.DurationUS` |
| `renderinggen/internal/overlay/semantic_contract_types.go:626,630` | `*i.StartUS > int64(^uint64(0)>>1)-*i.DurationUS` e `endUS > int64(^uint64(0)>>1)-999` |
| `renderinggen/internal/overlay/editoriallayers/document.go:264` | solo `DurationUS <= 0 \|\| StartUS < 0` (manca l'overflow) |
| `renderinggen/internal/overlay/editoriallayers/document.go:303` | `layer.StartUS+layer.DurationUS > a.document.Window.EndUS()` (somma non protetta) |

Sintomi concreti:
- **Change amplification**: cambiare la regola (es. ammettere `start == duration`,
  o cambiare il messaggio) richiede 9 modifiche in 5 file.
- **Semantic drift già presente**: `editoriallayers` non controlla l'overflow
  mentre `overlay` sì → vedi ticket 02.
- **3 spelling dello stesso limite**: `int64(^uint64(0)>>1)`, `maxInt64()`,
  `math.MaxInt64` (quest'ultimo disponibile ma non usato).

## Soluzione strutturale

### 1. Nuovo package `renderinggen/internal/timewindow`

Un solo owner della regola, testabile in isolamento, importabile sia da
`overlay` sia da `overlay/editoriallayers` (nessun ciclo).

`renderinggen/internal/timewindow/timewindow.go`:

```go
// Package timewindow owns the overflow-safe microsecond interval rules shared
// by the overlay validators and the editorial-layer admission gate. One rule,
// one implementation: start/duration spans must be non-negative, non-empty and
// must not overflow int64 when summed.
package timewindow

import "math"

// Span is a half-open microsecond interval [StartUS, StartUS+DurationUS).
type Span struct {
	StartUS    int64
	DurationUS int64
}

// Valid reports whether the span is non-negative, non-empty and cannot
// overflow int64 when its end is computed.
func (s Span) Valid() bool {
	return s.StartUS >= 0 && s.DurationUS > 0 && s.StartUS <= math.MaxInt64-s.DurationUS
}

// EndUS returns the exclusive end and true only when Valid.
func (s Span) EndUS() (int64, bool) {
	if !s.Valid() {
		return 0, false
	}
	return s.StartUS + s.DurationUS, true
}

// Contains reports whether inner lies fully inside outer. Both spans are
// assumed Valid; callers validate before comparing.
func Contains(outer, inner Span) bool {
	return inner.StartUS >= outer.StartUS &&
		inner.StartUS+inner.DurationUS <= outer.StartUS+outer.DurationUS
}
```

`renderinggen/internal/timewindow/timewindow_test.go`:

```go
package timewindow

import (
	"math"
	"testing"
)

func TestValidAndEndUS(t *testing.T) {
	cases := []struct {
		name       string
		span       Span
		wantValid  bool
		wantEndUS  int64
	}{
		{"valid", Span{10, 20}, true, 30},
		{"zero start ok", Span{0, 1}, true, 1},
		{"negative start", Span{-1, 5}, false, 0},
		{"zero duration", Span{0, 0}, false, 0},
		{"negative duration", Span{0, -1}, false, 0},
		{"max boundary ok", Span{math.MaxInt64 - 5, 5}, true, math.MaxInt64},
		{"overflow", Span{math.MaxInt64, 1}, false, 0},
	}
	for _, tc := range cases {
		if got := tc.span.Valid(); got != tc.wantValid {
			t.Errorf("%s: Valid() = %v, want %v", tc.name, got, tc.wantValid)
		}
		end, ok := tc.span.EndUS()
		if ok != tc.wantValid || end != tc.wantEndUS {
			t.Errorf("%s: EndUS() = (%d,%v), want (%d,%v)", tc.name, end, ok, tc.wantEndUS, tc.wantValid)
		}
	}
}
```

### 2. Sostituzioni file per file

#### `renderinggen/internal/overlay/semantic_editorial_compositions.go`

Aggiungere import:
```go
"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/timewindow"
```
Eliminare la funzione `maxInt64()` (riga 797) e sostituire le 7 validazioni:
```go
// validateEditorialEnvelope (riga ~220)
if composition.SchemaVersion != editorialCompositionSchemaV1 ||
    strings.TrimSpace(composition.CompositionID) == "" ||
    strings.TrimSpace(composition.SceneID) == "" ||
    !timewindow.Span{StartUS: composition.Window.StartUS, DurationUS: composition.Window.DurationUS}.Valid() {
    return fmt.Errorf("requires schema_version %q, composition_id, scene_id, and a positive non-overflowing window", editorialCompositionSchemaV1)
}
```
```go
// validateEditorialCompositionMember (riga ~294)
memberSpan := timewindow.Span{StartUS: member.StartUS, DurationUS: member.DurationUS}
if strings.TrimSpace(member.MemberID) == "" || !memberSpan.Valid() ||
    member.StartUS < composition.Window.StartUS ||
    member.StartUS+member.DurationUS > composition.Window.StartUS+composition.Window.DurationUS ||
    ... {
```
```go
// mapCalloutWindowUS (riga ~425)
if !timewindow.Span{StartUS: startUS, DurationUS: durationUS}.Valid() {
    return 0, 0, fmt.Errorf("map pin %q callout window needs start_us >= 0 and duration_us > 0", pinID)
}
```
```go
// editorialAttachmentWindowUS (riga ~663)
if !timewindow.Span{StartUS: startUS, DurationUS: durationUS}.Valid() {
    return 0, 0, fmt.Errorf("attachment %q window needs start_us >= 0 and duration_us > 0", id)
}
```
```go
// validateEditorialSummary (righe ~687 e ~698)
if !timewindow.Span{StartUS: member.StartUS, DurationUS: member.DurationUS}.Valid() {
    return fmt.Errorf("summary member has invalid timing")
}
...
if !timewindow.Span{StartUS: point.StartUS, DurationUS: point.DurationUS}.Valid() {
    return fmt.Errorf("summary point %d has invalid timing", index)
}
```
```go
// riga ~507 (attachment member)
if strings.TrimSpace(member.MemberID) == "" || strings.TrimSpace(member.EntityID) == "" ||
    member.StartUS < composition.Window.StartUS ||
    !timewindow.Span{StartUS: member.StartUS, DurationUS: member.DurationUS}.Valid() ||
    ... {
```

#### `renderinggen/internal/overlay/semantic_editorial_chain_attachments.go`

Aggiungere import `timewindow`, sostituire riga 72:
```go
if !timewindow.Span{StartUS: segment.StartUS, DurationUS: segment.DurationUS}.Valid() {
    return semanticItem{}, false, nil
}
```

#### `renderinggen/internal/overlay/chain_compile.go`

Aggiungere import `timewindow`, sostituire riga 117:
```go
if !timewindow.Span{StartUS: seg.StartUS, DurationUS: seg.DurationUS}.Valid() {
    return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d has invalid timing", ri.Item.ID, n)
}
```

#### `renderinggen/internal/overlay/semantic_contract_types.go`

Aggiungere import `timewindow`, sostituire riga 626:
```go
if !timewindow.Span{StartUS: *i.StartUS, DurationUS: *i.DurationUS}.Valid() {
    return fmt.Errorf("overlay: item %q has invalid start_us/duration_us", i.ID)
}
```
Riga 630, eliminare l'aritmetica con il magic number `999` e usare la stessa
regola più una costante nominata:
```go
const msCeilDivisor = int64(1000)
endUS, _ := timewindow.Span{StartUS: *i.StartUS, DurationUS: *i.DurationUS}.EndUS()
if endUS > math.MaxInt64-(msCeilDivisor-1) {
    return fmt.Errorf("overlay: item %q end_us overflows millisecond projection", i.ID)
}
```
(importare `math` se non già presente).

#### `renderinggen/internal/overlay/editoriallayers/document.go`

L'admission gate usa la stessa regola; vedi ticket 02 per il dettaglio
sull'overflow. In sintesi:
```go
if !timewindow.Span{StartUS: d.Window.StartUS, DurationUS: d.Window.DurationUS}.Valid() {
    return &Error{Code: CodeInvalidWindow, Detail: fmt.Sprintf("start=%d duration=%d", d.Window.StartUS, d.Window.DurationUS)}
}
```
e in `admitLayer`:
```go
layerEnd, ok := timewindow.Span{StartUS: layer.StartUS, DurationUS: layer.DurationUS}.EndUS()
if !ok {
    return &Error{Code: CodeInvalidWindow, LayerID: layerID, Detail: fmt.Sprintf("duration=%d", layer.DurationUS)}
}
if layer.StartUS < a.document.Window.StartUS || layerEnd > a.document.Window.EndUS() {
    return &Error{Code: CodeOutsideWindow, LayerID: layerID}
}
```

### 3. Gate anti-regressione

In `renderinggen/internal/architecture/duplicate_helpers_test.go` aggiungere:

```go
func TestMicrosecondWindowValidationHasOneOwner(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if path == filepath.Join(RepoRoot(), "renderinggen", "internal", "timewindow", "timewindow.go") {
			return
		}
		if strings.Contains(text, "uint64(0)>>1") || strings.Contains(text, "maxInt64()") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("microsecond overflow guard must live in internal/timewindow only; found in %v", offenders)
	}
}
```

## Verifica

```bash
cd renderinggen
go build ./...
go test ./internal/timewindow/ ./internal/overlay/ ./internal/overlay/editoriallayers/ ./internal/architecture/
python3 ../scripts/complexity_gate.py
```

Criterio di chiusura: `grep -rn "uint64(0)>>1\|maxInt64()" renderinggen --include='*.go'`
non restituisce nulla; i test di caratterizzazione esistenti
(`editoriallayers/admit_characterization_test.go`,
`semantic_editorial_*_test.go`) restano verdi senza modifiche.
