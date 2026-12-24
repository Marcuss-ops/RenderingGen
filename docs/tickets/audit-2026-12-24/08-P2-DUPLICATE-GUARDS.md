# [P2] Guardie e messaggi duplicati in transition_routes / chain_compile

Stato: DONE
Priorità: P2
SHA auditato: `eb6fc07`

## Evidenza e impatto

Duplicazione di **decisione** (non solo di testo) in due punti caldi.

### a) `queue/internal/server/transition_routes.go`

La stessa catena di validazione compare 5 volte (righe 63, 83, 162, 183, e la
variante manuale di `failPermanently`):

```go
if !decodeRequestBody(w, r, &req) || !requireWorker(w, req.Worker) || !requireLeaseGeneration(w, req.LeaseGeneration) {
    return
}
```

È il pattern che ha permesso al bug del ticket 03 di sfuggire: la variante
`failPermanently` ha reimplementato la guardia a mano, perdendo la risposta 400.
Finché la guardia è ripetuta, ogni nuovo handler può divergere.

### b) `renderinggen/internal/overlay/chain_compile.go`

Lo stesso wrapping di errore con lo stesso formato compare 9 volte:

```go
return resolvedItem{}, "", fmt.Errorf("overlay: chain item %q segment %d: %w", ri.Item.ID, n, err)
```

Un cambio di formato (es. aggiungere l'item kind) richiede 9 modifiche
(change amplification / shotgun surgery).

## Procedura

### 1. Unificare la guardia worker+lease

File: `queue/internal/server/transition_routes.go`.
Aggiungere l'helper accanto a `requireWorker` / `requireLeaseGeneration`:

```go
// requireWorkerLease is the single guard for worker-owned transitions. It
// writes the 400 response itself and returns false when either field is
// invalid, so a handler cannot return a silent 2xx on a malformed body.
func requireWorkerLease(w http.ResponseWriter, worker string, generation int64) bool {
	if !requireWorker(w, worker) {
		return false
	}
	return requireLeaseGeneration(w, generation)
}
```

Sostituire le 5 catene con:

```go
if !decodeRequestBody(w, r, &req) || !requireWorkerLease(w, req.Worker, req.LeaseGeneration) {
    return
}
```

Per `failPermanently` (dopo il ticket 03) usare la stessa guardia più il check
del reason che scrive 400. In `rendered`, `progress`, `renew`, `complete`,
`fail` il comportamento resta identico (stessi status, stesso ordine:
body → worker → generation).

### 2. Test della guardia

In `queue/internal/server/transition_routes_test.go` (nuovo o esistente)
aggiungere un test tabellare che per OGNI endpoint di transizione invia:
`{}`, `{"worker":"w"}` (senza generation), `{"lease_generation":1}` (senza
worker) e asserisce `400`:

```go
func TestTransitionHandlersRejectMalformedWorkerLease(t *testing.T) {
	ts := newServer(t)
	bodies := []string{`{}`, `{"worker":"w"}`, `{"lease_generation":1}`}
	paths := []string{
		"/jobs/x/complete", "/jobs/x/rendered", "/jobs/x/fail",
		"/jobs/x/fail-permanent", "/jobs/x/renew", "/jobs/x/progress",
	}
	for _, p := range paths {
		for _, body := range bodies {
			resp := post(t, ts.URL+p, body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s %s: status=%d, want 400", p, body, resp.StatusCode)
			}
			resp.Body.Close()
		}
	}
}
```

### 3. Unificare il wrapping degli errori di segmento

File: `renderinggen/internal/overlay/chain_compile.go`.

Aggiungere:

```go
// chainSegmentError is the single error shape for a failed chain segment.
// Keeping it in one function prevents a format change from needing nine edits.
func chainSegmentError(chainID string, n int, err error) error {
	return fmt.Errorf("overlay: chain item %q segment %d: %w", chainID, n, err)
}
```

Sostituire le 9 occorrenze in `resolveChainSegment` e `compilePanChain` con
`chainSegmentError(ri.Item.ID, n, err)`. Esempio:

```go
if err := validateTextElementContract(segItem); err != nil {
	return resolvedItem{}, "", chainSegmentError(ri.Item.ID, n, err)
}
```

I casi che oggi hanno un messaggio diverso (`... segment %d has invalid timing`,
`... segments escapes the chain window`, `... collapses to no frames`) restano
invariati: non sono duplicati del wrapper.

### 4. Pin architetturale

In `renderinggen/internal/architecture/duplicate_helpers_test.go` aggiungere:

```go
func TestTransitionHandlersShareTheWorkerLeaseGuard(t *testing.T) {
	text := readText(t, filepath.Join(RepoRoot(), "queue", "internal", "server", "transition_routes.go"))
	if strings.Count(text, "requireWorkerLease(") < 5 {
		t.Fatalf("transition_routes.go must use requireWorkerLease in every transition handler; found %d uses",
			strings.Count(text, "requireWorkerLease("))
	}
}
```

(Va aggiornato il conteggio se in futuro si aggiungono/rimuovono handler; il
test rende esplicito il vincolo.)

### 5. Verifica

```bash
cd queue && go test ./internal/server/ -count=1
cd ../renderinggen && go test ./internal/overlay/ -run 'Chain|Segment' -count=1
go test ./internal/architecture/ -run 'TransitionHandlers' -count=1
```

## Definition of done

- [ ] Nessun handler di transizione duplica la catena `requireWorker` +
      `requireLeaseGeneration`.
- [ ] `chainSegmentError` usato per tutti i 9 wrapping di segmento.
- [ ] Test tabellare 400 su tutti gli endpoint di transizione.
- [ ] Test architetturale che pinna la guardia condivisa.
- [ ] Suite queue e overlay verdi.

## Rollback

Revert del commit: refactoring puro, comportamento HTTP e messaggi d'errore
invariati (tranne il fix del ticket 03, che resta separato).
