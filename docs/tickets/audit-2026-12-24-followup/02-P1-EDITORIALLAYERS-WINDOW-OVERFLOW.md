# [P1] `editoriallayers.Window` non valida l'overflow e `EndUS()` può andare in wrap-around

Stato: DONE
Priorità: P1
Categoria: Boundary validation / Integer overflow / SSOT

## Evidenza fattuale

`renderinggen/internal/overlay/editoriallayers/document.go`

```go
// riga 82
type Window struct {
    StartUS    int64 `json:"start_us"`
    DurationUS int64 `json:"duration_us"`
}

// riga 88
func (w Window) EndUS() int64 { return w.StartUS + w.DurationUS }
```

`admitHeader` (riga 264) valida solo:

```go
if d.Window.DurationUS <= 0 || d.Window.StartUS < 0 {
    return &Error{Code: CodeInvalidWindow, ...}
}
```

Non c'è il controllo di overflow che invece esiste in
`overlay.semantic_editorial_compositions.go:220-222`
(`StartUS > maxInt64()-DurationUS`). Conseguenza concreta: un documento con
`window.start_us = MaxInt64 - 1` e `window.duration_us = 10` passa
`admitHeader`; `EndUS()` restituisce un valore negativo (wrap-around), e
`admitLayer` (riga 303):

```go
if layer.StartUS < a.document.Window.StartUS ||
   layer.StartUS+layer.DurationUS > a.document.Window.EndUS() {
```

confronta contro un end negativo, rifiutando o accettando layer in modo
incoerente; inoltre `layer.StartUS+layer.DurationUS` non è protetto. È un bug
latente (nessun test lo copre) e una divergenza SSOT rispetto al gemello
`overlay`.

Secondo problema nello stesso file: il tipo
`editorialCompositionWindow` in `semantic_editorial_compositions.go:28`
(`struct{ StartUS, DurationUS int64 }`) duplica `editoriallayers.Window` con
gli stessi tag JSON. Due tipi per lo stesso fatto.

## Soluzione strutturale

Prerequisito: il package `internal/timewindow` del ticket 01.

### 1. `editoriallayers/document.go` — Valid() e EndUS() sicuri

```go
// Window is the composition extent on the canonical timeline.
type Window struct {
	StartUS    int64 `json:"start_us"`
	DurationUS int64 `json:"duration_us"`
}

// Valid reports whether the window is non-negative, non-empty and cannot
// overflow int64 at its end. This is the ONLY window validity rule.
func (w Window) Valid() bool {
	return timewindow.Span{StartUS: w.StartUS, DurationUS: w.DurationUS}.Valid()
}

// EndUS returns the exclusive end. Callers must have checked Valid(); if they
// have not, the second return is false and the value is 0.
func (w Window) EndUS() (int64, bool) {
	return timewindow.Span{StartUS: w.StartUS, DurationUS: w.DurationUS}.EndUS()
}
```

`import "github.com/Marcuss-ops/RenderingGen/renderinggen/internal/timewindow"`.

`admitHeader`:

```go
func (d *Document) admitHeader() error {
	if d == nil {
		return &Error{Code: CodeMissingField, Detail: "document"}
	}
	if strings.TrimSpace(d.CompositionID) == "" {
		return &Error{Code: CodeMissingField, Detail: "composition_id"}
	}
	if strings.TrimSpace(d.SceneID) == "" {
		return &Error{Code: CodeMissingField, Detail: "scene_id"}
	}
	if !d.Window.Valid() {
		return &Error{Code: CodeInvalidWindow, Detail: fmt.Sprintf("start=%d duration=%d", d.Window.StartUS, d.Window.DurationUS)}
	}
	return nil
}
```

`admitLayer` (riga 300-304):

```go
	layerSpan := timewindow.Span{StartUS: layer.StartUS, DurationUS: layer.DurationUS}
	if !layerSpan.Valid() {
		return &Error{Code: CodeInvalidWindow, LayerID: layerID, Detail: fmt.Sprintf("duration=%d", layer.DurationUS)}
	}
	layerEnd, _ := layerSpan.EndUS()
	windowEnd, _ := a.document.Window.EndUS()
	if layer.StartUS < a.document.Window.StartUS || layerEnd > windowEnd {
		return &Error{Code: CodeOutsideWindow, LayerID: layerID}
	}
```

Nota: `admitHeader` è sempre chiamato prima di `admitLayer` in `Admit()`
(vedi `document.go:225-245`), quindi `windowEnd, _` è sicuro. Se preferisci
evitare il blank identifier, propaga `ok` in un errore `CodeInvalidWindow`.

Aggiornare l'unico call-site di `EndUS()` (riga 303) e il test di
caratterizzazione `admit_characterization_test.go` se costruisce `Window`
fuori range.

### 2. Eliminare il tipo duplicato

In `semantic_editorial_compositions.go:22,28`:

```go
type editorialCompositionWire struct {
	SchemaVersion string                          `json:"schema_version"`
	CompositionID string                          `json:"composition_id"`
	SceneID       string                          `json:"scene_id"`
	Window        editoriallayers.Window          `json:"window"`
	...
}
```

e rimuovere `type editorialCompositionWindow struct{...}`. I due test che usano
`editorialCompositionWindow` (`semantic_editorial_entity_attachment_test.go:37`,
`semantic_editorial_map_callout_admission_test.go:54`) passano a
`editoriallayers.Window` (che ha la stessa forma JSON: i literal con campi
nominati compilano senza modifiche).

### 3. Test di regressione

Nuovo `renderinggen/internal/overlay/editoriallayers/document_window_test.go`:

```go
package editoriallayers

import "testing"

func TestAdmitRejectsOverflowingWindow(t *testing.T) {
	doc := &Document{
		CompositionID: "comp-1",
		SceneID:       "scene-1",
		Window:        Window{StartUS: (1 << 62), DurationUS: (1 << 62)},
		Layers:        []Layer{{LayerID: "l1", Role: RoleBackground, DurationUS: 1_000_000}},
	}
	if _, err := doc.Admit(); err == nil {
		t.Fatal("a window whose end overflows int64 must be rejected")
	}
}

func TestAdmitRejectsOverflowingLayer(t *testing.T) {
	doc := &Document{
		CompositionID: "comp-1",
		SceneID:       "scene-1",
		Window:        Window{StartUS: 0, DurationUS: 10_000_000},
		Layers:        []Layer{{LayerID: "l1", Role: RoleBackground, StartUS: 1 << 62, DurationUS: 1 << 62}},
	}
	if _, err := doc.Admit(); err == nil {
		t.Fatal("a layer whose end overflows int64 must be rejected")
	}
}
```

## Verifica

```bash
cd renderinggen
go build ./...
go test ./internal/overlay/editoriallayers/ ./internal/overlay/ ./internal/architecture/
```

Criterio di chiusura: nessun `StartUS+DurationUS` non protetto in
`editoriallayers`; `grep -n "type editorialCompositionWindow"` vuoto;
`admit_characterization_test.go` invariato e verde.
