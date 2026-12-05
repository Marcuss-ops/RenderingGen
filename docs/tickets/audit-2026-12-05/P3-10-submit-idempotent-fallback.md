# P3-10 — `Service.SubmitIdempotent` mantiene un secondo percorso di idempotenza non atomico

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** repository.IdempotencyRepository (l'unica semantica)

## Evidenze

queue/internal/service/service.go:126-145 (ramo `else`)
queue/internal/repository/repository.go:139-143 (interfaccia)
queue/internal/repository/memory/repository.go:61-68 (assert di implementazione)
queue/internal/repository/postgres/repository.go (implementazione)

## Fatto duplicato / rischio

`SubmitIdempotent` ha due implementazioni della stessa decisione:

```go
if idem, ok := s.repo.(repository.IdempotencyRepository); ok {
    canonical, created, err := idem.SubmitIdempotent(ctx, job)   // atomico
    ...
}
if err := s.repo.Submit(ctx, job); err != nil { ... }             // non atomico
canonical, err := s.repo.Get(ctx, job.ID)
return canonical, true, err
```

Entrambi i repository spediti (memory e postgres) implementano l'interfaccia,
quindi il secondo ramo non è raggiunto da nessun percorso di produzione. È però
compilato e mantenuto: un repository futuro (o un mock) che non implementa
l'interfaccia ottiene silenziosamente una semantica diversa — `created` sempre
`true`, nessun confronto con la richiesta canonica, e una finestra in cui un
retry concorrente può inserire un secondo job o leggere `Get` dopo che un altro
writer ha cambiato lo stato. Il contratto "idempotent submit returns the
canonical job and reports created" esiste quindi in due posti, uno corretto e uno
approssimato.

## Perché è un problema architetturale

È un fallback che crea una seconda Source of Truth per l'idempotenza, nel punto
che decide se un retry del producer produce un nuovo render. Il tipo di bug che
può introdurre (doppio job, `created=true` su un replay) è esattamente quello
che l'interfaccia esiste per impedire, e non sarebbe visibile nei test finché
tutti i repository di test implementano l'interfaccia.

## Intervento consigliato

Restringere il campo di `Service.repo` (o di `New`) a un tipo che includa
`IdempotencyRepository`, così il ramo non compila; oppure restituire un errore
esplicito "repository does not support idempotent submit" invece del fallback
non atomico. Aggiungere un test che un repository privo dell'interfaccia venga
rifiutato alla costruzione.

## Criteri di accettazione

- [x] Non esiste un percorso non atomico di submit idempotente.
- [x] Un repository senza `IdempotencyRepository` fallisce esplicitamente.
- [x] I test di replay (`queue/internal/service/replay_test.go`,
      `idempotency_parity_test.go`) restano verdi.

## Risoluzione

Il ramo `Submit`+`Get` è stato rimosso dal percorso **idempotente**: una chiave
di idempotenza ora richiede `repository.IdempotencyRepository` e un repository
che non lo implementa riceve un errore di capability esplicito. Il submit senza
chiave resta disponibile su qualunque `JobRepository`, perché non c'è alcun
contratto idempotente da onorare.

`TestIdempotentSubmitRequiresAtomicRepository` usa un wrapper che incorpora
l'**interfaccia** `JobRepository` (non il backend concreto), così il metodo
`SubmitIdempotent` non viene promosso: verifica l'errore esplicito con chiave e
il successo del submit semplice.

## Rischio di regressione

**Basso.** Il ramo è oggi irraggiungibile con i repository spediti, e i test di
replay/idempotenza restano verdi.
