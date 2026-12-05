# P2-13 — `Notifier.Forget` scandisce due volte la coda dei waiter e `present` è una seconda verità

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** queue/internal/service/notify.go

## Evidenze

queue/internal/service/notify.go:33-40 (`present`), 51-67 (`Notify`), 87-121
(`Done`, `Forget`), 101-121 (due scansioni lineari in `Forget`)

## Fatto duplicato / rischio

Un waiter è rappresentato in due strutture: la slice FIFO `queue` e la mappa
`present`. `Done` inserisce in entrambe, `Notify`/`Broadcast` rimuovono da
entrambe, `Forget` rimuove da entrambe con **due cicli lineari separati**:

```go
for i, q := range n.queue { ... }        // O(n)
for k := range n.present { ... }         // O(n), seconda scansione
```

`present` non aggiunge capacità: ogni operazione che tocca `queue` tocca
`present` nella stessa sezione critica, e `Notify` salta le entry "stale" che
`Forget` non ha ancora rimosso. È la definizione di seconda Source of Truth per
"questo waiter è parcheggiato".

Il costo è nel percorso dei long-poll: ogni worker parcheggiato fa
`Done`→`Forget` a ogni scadenza (re-poll 1s→10s per `WaitAndClaim`, 250ms→2s per
`WaitState`). Con N waiter, ogni `Forget` è O(N) e il traffico complessivo è
O(N²) per unità di tempo, tutto sotto `n.mu` — lo stesso mutex che `Notify`
prende a ogni submit/complete. Su una flotta ampia il lock del notifier diventa
un punto di serializzazione del control plane.

## Perché è un problema architetturale

Il notifier è deliberatamente l'unico segnale di wake-up (vedi il commento di
testa): la sua latenza è la latenza di claim. Una struttura dati quadratica con
due rappresentazioni dello stesso fatto è esattamente il tipo di debito che non
si vede nei test a 2 waiter e si manifesta a 30.

## Intervento consigliato

Una sola struttura: `map[<-chan struct{}]*list.Element` + `container/list`
(`List.Remove` è O(1) con l'elemento), oppure una slice con indice e tombstone
compattate in `Notify`. `Forget` deve essere O(1) e non deve esistere un secondo
insieme da mantenere. In alternativa, se si vuole mantenere la slice, `present`
va eliminato e la rimozione deve usare lo stesso indice trovato nel primo ciclo.

## Criteri di accettazione

- [x] `Forget` è O(1) (o O(log n)), non due scansioni lineari.
- [x] Esiste una sola struttura che dice "waiter parcheggiato".
- [x] `TestWaitAndClaimConcurrentSubmitWakeDeliversOnce` e i test di
      `Broadcast`/`Forget` restano verdi.

## Risoluzione

Il notifier usa ora `container/list`: la lista possiede l'ordine FIFO e
`present` è il suo **indice** (`map[<-chan struct{}]*list.Element`), aggiornato
nella stessa sezione critica. `Forget` è un lookup più un unlink O(1);
`Notify`/`Broadcast` rimuovono dalla lista e dall'indice prima di chiudere il
canale, quindi non esiste più uno stato "stale" da saltare e non esiste un
secondo insieme con un ciclo di vita proprio. L'helper di test
`parkedWaiters` legge `queue.Len()`.

`TestNotifierForgetPreservesFIFOOrder` pinna l'ordine dopo un `Forget` e il
single-wake; `TestWaitState*` e `TestWaitAndClaimConcurrentSubmitWakeDeliversOnce`
restano verdi sotto `-race`.

## Rischio di regressione

**Medio.** La FIFO "longest-parked first" e la semantica di single-wake sono
pinnate da test: la sostituzione deve preservare l'ordine, non solo la
complessità.
