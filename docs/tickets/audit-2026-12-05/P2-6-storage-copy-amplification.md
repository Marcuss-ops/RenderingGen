# P2-6 — `storage.Get` copia i byte per ogni waiter

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** renderinggen/internal/storage

## Evidenze

renderinggen/internal/storage/storage.go:114-135,294-300

## Fatto duplicato / rischio

I byte immutabili vengono copiati per ogni consumatore.

## Criteri di accettazione

- [x] Esiste un contratto di ownership read-only o un reader condiviso.
- [x] Un test prova che i waiter non mutano i byte condivisi.
- [x] Nessuna regressione di race/correttezza.

## Risoluzione

`storage.Get` ora restituisce una vista **immutabile e condivisa**: il chiamante non deve modificarla e deve copiarla se vuole ownership. `memCache.GetShared` restituisce il backing array L1 senza copia; `Client.finishFetch` adotta i byte verificati del leader invece di copiarli per ogni follower. L'accessor difensivo `memCache.Get` resta per i chiamanti che richiedono una copia. Audit dei consumer di produzione: `prepared_render_package.go` e il fallback di `LocalPath` sono read-only. Test: `TestGetReturnsSharedL1Backing`, `TestGetConcurrentReadersShareBytes`, `TestL1GetSharedReturnsTheCacheBacking`; `go test -race ./internal/storage/...` verde.

Benchmark `BenchmarkGetFanOut` (24 goroutine, payload 64 KiB, L1 caldo): **65553 B/op, 1 alloc/op, 33381 ns/op** prima; **0 B/op, 0 alloc/op, ~146–148 ns/op** dopo.
