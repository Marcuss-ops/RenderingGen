# [P1] Parent finalizer: lease renewal senza retry né diagnosi

Stato: DONE
Priorità: P1
SHA auditato: `eb6fc07`

## Evidenza e impatto

`renderinggen/internal/processor/finalization.go:293-323`
(`(*ParentFinalizer).startParentLeaseRenewal`):

```go
case <-ticker.C:
    if err := f.queue.Renew(workCtx, parentID, claimedJob.LeaseGeneration); err != nil {
        cancel()
        return
    }
```

Confronto con il percorso worker `renderinggen/cmd/renderinggen/lease.go:85-119`
(`renewWithRetry`): lì un errore transitorio viene ritentato con backoff
esponenziale + jitter, il 409 (`queue.RenewConflictError`) è fail-fast e ogni
tentativo è loggato. Nel parent finalizer:

- **un solo tentativo**: un blip di rete o un riavvio della queue durante una
  assembly di minuti annulla il contesto e abortisce il finalize;
- **nessun log**: `cancel()` silenzioso, l'errore che risale al chiamante è un
  generico `context canceled` e non si distingue da una cancellazione utente;
- **conseguenza**: il parent resta in `finalizing` fino alla scadenza lease e
  viene ri-finalizzato da un altro worker (costo di assemblaggio/upload ripetuto),
  esattamente il failure mode che `withLeaseVoid` evita sul worker.

Inoltre in `cmd/renderinggen/lease.go` la logica di retry esiste ma è in
`package main`, non riutilizzabile dal processor: la causa strutturale è che la
policy di lease renewal non ha un owner unico.

## Procedura

### 1. Estrarre la policy in un package interno condiviso

Nuovo file: `renderinggen/internal/leaserenew/leaserenew.go` (stdlib +
`internal/queue`).

```go
// Package leaserenew implements the single retry/backoff policy for queue
// lease renewal. Both the worker pools and the parent finalizer use it so a
// transient queue blip cannot abort one path while the other survives.
package leaserenew

import (
	"context"
	"errors"
	"log"
	"math/rand"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
)

// Client is the lease surface the policy needs. *queue.Client and
// processor.ParentQueue satisfy it.
type Client interface {
	Renew(ctx context.Context, id string, generation int64) error
}

// Policy is the bounded retry budget for one renewal window.
type Policy struct {
	// Attempts is the total number of tries, including the first.
	Attempts int
	// Backoff is the first retry delay; it doubles per attempt up to interval.
	Backoff time.Duration
}

// Jitter20 spreads a backoff by +/-20% so a fleet does not retry in lockstep.
func Jitter20(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	delta := d / 5
	j := rand.Int63n(int64(2*delta + 1)) - int64(delta)
	return d + time.Duration(j)
}

// RenewWithRetry renews the lease until it succeeds, the queue reports a
// definitive ownership loss (409), the attempt budget is spent or ctx ends.
func RenewWithRetry(ctx context.Context, q Client, jobID string, generation int64, interval time.Duration, p Policy) bool {
	attempts := p.Attempts
	if attempts < 1 {
		attempts = 1
	}
	backoff := p.Backoff
	if backoff <= 0 {
		backoff = time.Second
	}
	for attempt := 1; ; attempt++ {
		err := q.Renew(ctx, jobID, generation)
		if err == nil {
			return true
		}
		if errors.Is(err, queue.RenewConflictError) {
			return false
		}
		if attempt >= attempts || ctx.Err() != nil {
			return false
		}
		wait := Jitter20(backoff)
		log.Printf("lease renew job %s attempt %d/%d failed, retrying in %s: %v",
			jobID, attempt, attempts, wait, err)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		backoff *= 2
		if interval > 0 && backoff >= interval {
			backoff = interval
		}
	}
}
```

Test: `renderinggen/internal/leaserenew/leaserenew_test.go`
- renewer finto che fallisce 2 volte e poi riesce → `RenewWithRetry` true, 3 chiamate;
- renewer che ritorna `queue.RenewConflictError` → false immediato, 1 chiamata;
- budget esaurito → false dopo `Attempts` chiamate;
- `ctx` cancellato durante il backoff → false senza attendere il timer;
- `Jitter20` dentro `[0.8d, 1.2d]`.

### 2. Far delegare `cmd/renderinggen/lease.go`

File: `renderinggen/cmd/renderinggen/lease.go`.
Sostituire il corpo di `renewWithRetry` con la chiamata al package (firme
invariate per non toccare i chiamanti):

```go
func renewWithRetry(ctx context.Context, jobID string, generation int64, q *queue.Client, interval time.Duration, timings config.PipelineConfig) bool {
	return leaserenew.RenewWithRetry(ctx, q, jobID, generation, interval, leaserenew.Policy{
		Attempts: timings.LeaseRenewAttempts,
		Backoff:  timings.LeaseRenewBackoff,
	})
}
```

Rimuovere `jitter20` e l'import `math/rand` da `lease.go`; `sleepCtx` resta.
`lease_test.go` continua a testare il wrapper; il comportamento è identico
(la vecchia logica viene solo spostata).

### 3. Usare la policy nel parent finalizer

File: `renderinggen/internal/processor/finalization.go`.

Aggiungere due campi a `ParentFinalizer` con default in `NewParentFinalizer`:

```go
type ParentFinalizer struct {
	...
	leaseRenewAttempts int
	leaseRenewBackoff  time.Duration
}

func NewParentFinalizer(...) *ParentFinalizer {
	return &ParentFinalizer{
		...
		leaseRenewAttempts: 3,
		leaseRenewBackoff:  2 * time.Second,
	}
}
```

Riscrivere `startParentLeaseRenewal`:

```go
func (f *ParentFinalizer) startParentLeaseRenewal(ctx context.Context, parentID string, claimedJob *queue.Job) (context.Context, func()) {
	workCtx, cancel := context.WithCancel(ctx)
	if claimedJob == nil || claimedJob.Lease <= 0 {
		return workCtx, cancel
	}
	interval := claimedJob.Lease / 2
	if interval <= 0 {
		interval = time.Second
	}
	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if leaserenew.RenewWithRetry(workCtx, f.queue, parentID, claimedJob.LeaseGeneration, interval, leaserenew.Policy{
					Attempts: f.leaseRenewAttempts,
					Backoff:  f.leaseRenewBackoff,
				}) {
					continue
				}
				log.Printf("parent %s: lease renew failed permanently, aborting finalization", parentID)
				cancel()
				return
			}
		}
	}()
	return workCtx, func() {
		cancel()
		<-renewDone
	}
}
```

`ParentQueue` ha già `Renew(context.Context, string, int64) error`, quindi
soddisfa `leaserenew.Client` senza modifiche. Aggiungere l'import
`internal/leaserenew`.

Nota di attribuzione: se si vuole distinguere l'abort da lease perso da una
cancellazione utente, usare `context.WithCancelCause` e `cancel(ErrLeaseLost)`;
in quel caso i chiamanti che controllano `ctx.Err()` vanno lasciati invariati,
e `context.Cause(workCtx)` riporta la causa. È un miglioramento opzionale:
il log esplicito è già sufficiente per diagnosi e metriche.

### 4. Test di regressione

File: `renderinggen/internal/processor/finalization_test.go`.

Aggiungere un fake `ParentQueue` wrappato che faccia fallire `Renew` con un
errore transitorio per le prime N chiamate (poi successo) e verificare che
`Finalize` completi. Serve che il lease del claimed parent sia > 0: il fake
esistente lo imposta; esporre un contatore `renewCalls` per asserire che il
retry è avvenuto. Aggiungere anche il caso 409 (`queue.RenewConflictError`)
che deve abortire subito senza retry.

Test manuale del wrapper:
```bash
cd renderinggen
go test ./internal/leaserenew/ ./cmd/renderinggen/ ./internal/processor/ -run 'Lease|Renew|Finalize' -count=1
```

## Definition of done

- [ ] `internal/leaserenew` esiste, testato, e `cmd/renderinggen/lease.go` non
      contiene più la policy duplicata.
- [ ] `startParentLeaseRenewal` usa `RenewWithRetry`, logga il fallimento
      permanente e non abortisce su un singolo errore transitorio.
- [ ] Test: retry su errore transitorio, fail-fast su 409, cancellazione ctx.
- [ ] `go test ./... -count=1` verde in renderinggen.

## Rollback

Revert del commit: i campi nuovi hanno default costruttore, nessuna modifica al
formato wire o al contratto queue. I test esistenti restano validi.
