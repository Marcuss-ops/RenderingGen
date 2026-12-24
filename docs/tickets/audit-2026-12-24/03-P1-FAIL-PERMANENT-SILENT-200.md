# [P1] POST fail-permanent risponde 200 su richiesta invalida

Stato: DONE
Priorità: P1
SHA auditato: `eb6fc07`

## Evidenza e impatto

File: `queue/internal/server/transition_routes.go`, handler `failPermanently`
(righe 94-113):

```go
if !decodeRequestBody(w, r, &req) {
    return
}
if req.Worker == "" || req.Data.Reason == "" || !requireLeaseGeneration(w, req.LeaseGeneration) {
    return
}
```

Se `req.Worker == ""` o `req.Data.Reason == ""` la condizione è vera e la
funzione fa `return` **senza scrivere nessuna risposta**. In `net/http` un
handler che non scrive nulla produce un `200 OK` con body vuoto.

Conseguenze:
- il client (`queue.Client.FailPermanently` → `c.report`) considera riuscita la
  transizione e non ritenta: il job **non** viene marcato `failed`, resta nel
  lease/claim cycle e può essere reclamato e ri-renderizzato;
- è esattamente il pattern "dichiara successo senza aver completato": la
  richiesta viene accettata dal punto di vista HTTP ma la transizione non avviene;
- gli altri handler (`fail`, `complete`, `rendered`, `progress`, `renew`) usano
  `requireWorker` che scrive `400 Bad Request`; solo `failPermanently` devia dal
  contratto perché valida a mano senza risposta.

Nota: `requireLeaseGeneration` scrive correttamente il 400, ma è in corto
circuito dietro `req.Worker == ""` / `reason == ""`, quindi il caso più comune
(worker o reason mancanti) non viene mai segnalato.

## Procedura

### 1. Correggere il handler

File: `queue/internal/server/transition_routes.go`.
Sostituire il blocco di validazione di `failPermanently` con quello canonico
più il controllo del reason che scrive l'errore:

```go
func (s *Server) failPermanently(w http.ResponseWriter, r *http.Request) {
	id := parseJobID(r)
	var req struct {
		Worker          string `json:"worker"`
		LeaseGeneration int64  `json:"lease_generation"`
		Data            struct {
			Reason string `json:"reason"`
		} `json:"data"`
	}
	if !decodeRequestBody(w, r, &req) || !requireWorker(w, req.Worker) || !requireLeaseGeneration(w, req.LeaseGeneration) {
		return
	}
	if req.Data.Reason == "" {
		http.Error(w, "reason is required", http.StatusBadRequest)
		return
	}
	if err := s.svc.FailPermanently(r.Context(), id, req.Worker, req.LeaseGeneration, req.Data.Reason); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
```

(La deduplicazione della guardia con gli altri handler è trattata nel ticket
`08-P2-DUPLICATE-GUARDS.md`; qui la priorità è la correttezza della risposta.)

### 2. Test di regressione

File: `queue/internal/server/server_test.go`.
Aggiungere un test che pinna il contratto HTTP: nessuna richiesta invalida
deve restituire un 2xx.

```go
func TestFailPermanentlyRejectsInvalidBody(t *testing.T) {
	ts := newServer(t)
	resp := post(t, ts.URL+"/jobs", `{"id":"drive-invalid","render_plan":{},"assets":[]}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("submit: status=%d", resp.StatusCode)
	}
	resp = post(t, ts.URL+"/jobs/claim", `{"worker":"worker-1"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("claim: status=%d", resp.StatusCode)
	}
	resp.Body.Close()

	cases := []struct {
		name string
		body string
	}{
		{"missing worker", `{"lease_generation":1,"data":{"reason":"boom"}}`},
		{"missing reason", `{"worker":"worker-1","lease_generation":1,"data":{}}`},
		{"missing generation", `{"worker":"worker-1","data":{"reason":"boom"}}`},
	}
	for _, tc := range cases {
		resp := post(t, ts.URL+"/jobs/drive-invalid/fail-permanent", tc.body)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status=%d, want 400", tc.name, resp.StatusCode)
		}
		resp.Body.Close()
	}
	// Il job non deve essere diventato terminale.
	resp, err := http.Get(ts.URL + "/jobs/drive-invalid")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var job map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job["state"] == string(model.StateFailed) {
		t.Fatalf("invalid fail-permanent mutated job state to %v", job["state"])
	}
}
```

### 3. Audit degli altri handler per lo stesso pattern

Aggiungere un test di contratto generico in `transition_routes_test.go`
(opzionale ma consigliato): tabella di tutti gli endpoint di transizione con body
invalido (`{}`), asserire sempre `StatusBadRequest` e mai `2xx`. Vanno inclusi
`complete`, `rendered`, `fail`, `fail-permanent`, `renew`, `progress`. Questo
avrebbe catturato il difetto in CI.

### 4. Verifica

```bash
cd queue
go test ./internal/server/ -run 'FailPermanently|Invalid' -count=1
gofmt -l internal/server
```

## Definition of done

- [ ] `failPermanently` risponde 400 per worker/reason/generation mancanti o non validi.
- [ ] Esiste un test che fallisce sul codice pre-fix (200) e passa post-fix (400).
- [ ] Nessun endpoint di transizione può rispondere 2xx a un body invalido.
- [ ] `go test ./... -count=1` verde nel modulo queue.

## Rollback

Revert del commit: modifica locale al solo handler HTTP; nessuna migrazione,
nessun cambio di schema o wire contract.
