# P1-3 — L'ingresso coda ignora i campi JSON sconosciuti

- **Priorità:** P1
- **Stato:** risolto
- **Owner canonico:** queue/internal/server (decode unico)

## Evidenze

queue/internal/server/transition_routes.go:21-27; submit_routes.go:31,82

## Fatto duplicato / rischio

Il contratto accettato è più largo della struct.

## Criteri di accettazione

- [x] `DisallowUnknownFields` attivo.
- [x] Un campo typo produce 400 con il nome del campo.
- [x] I test dei producer esistenti passano.

## Risoluzione

Attivato `DisallowUnknownFields` nel decoder condiviso; aggiunti test per campo sconosciuto e corpo valido. Il test di lease ha rivelato un `total_frames` silenziosamente ignorato (corretto in `frames_total`). `go test ./internal/server/...` verde.
