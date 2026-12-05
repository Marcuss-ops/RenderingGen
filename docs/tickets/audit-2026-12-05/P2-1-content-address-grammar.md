# P2-1 — Grammatica content-address in tre copie

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** objectstore/internal/store

## Evidenze

queue/cmd/artifact-keys/main.go:269-281; objectstore/internal/store; infra/systemd/renderinggen-artifact-keys-wrapper.sh:65

## Fatto duplicato / rischio

La definizione di indirizzo canonico è duplicata.

## Criteri di accettazione

- [x] Un solo validatore canonico.
- [x] Il wrapper non reimplementa la regex.
- [x] I test coprono maiuscole, lunghezza e caratteri invalidi.

## Risoluzione

La grammatica vive ora nel modulo condiviso `contentaddress` (`IsCanonical`, `SHA256HexLen`). `objectstore/internal/store.CanonicalContentAddress` e `queue/cmd/artifact-keys.isContentAddress` delegano entrambi; il wrapper shell estrae i token con `grep -oE '[0-9a-f]{64}'` e non reimplementa la regex. `queue` e `objectstore` hanno un `replace` locale verso `../contentaddress`; i due Dockerfile copiano il modulo. Test: `contentaddress` copre lunghezza, maiuscole, caratteri invalidi e prefissi; `make test-gofmt`, `make test-module-standalone`, `make test-unit` includono il quarto modulo.
