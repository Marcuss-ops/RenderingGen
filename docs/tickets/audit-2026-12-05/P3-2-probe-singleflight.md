# P3-2 — `ProbeFileCached` non ha singleflight

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** renderinggen/internal/media

## Evidenze

renderinggen/internal/media/probe.go:31-63

## Fatto duplicato / rischio

Due richieste concorrenti sullo stesso hash eseguono due ffprobe.

## Criteri di accettazione

- [x] Un singleflight per storageKey.
- [x] L'eviction non è arbitraria o è documentata.
- [x] I test di cache passano.

## Risoluzione

Aggiunto `probeInflight`: i waiter sullo stesso `storageKey` aspettano il risultato del leader, rispettando `ctx.Done()`. L'eviction resta arbitraria ma è documentata nel commento della cache. `go test ./internal/media/...` verde.
