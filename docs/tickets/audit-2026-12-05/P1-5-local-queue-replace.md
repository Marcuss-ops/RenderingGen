# P1-5 — Il worker compila contro queue@v0.1.0, non contro il client locale

- **Priorità:** P1
- **Stato:** risolto
- **Owner canonico:** renderinggen/go.mod + CI/Docker

## Evidenze

renderinggen/go.mod (require queue v0.1.0, replace assente); infra/docker/renderinggen-worker.Dockerfile (copia queue/ in /queue); .github/workflows/build.yaml test-renderinggen

## Fatto duplicato / rischio

Il worker e il client della coda sono due Source of Truth finché il replace locale non esiste: le modifiche a queue/client non raggiungono il worker.

## Criteri di accettazione

- [x] `renderinggen/go.mod` contiene il replace locale.
- [x] `go list -m` mostra `=> ../queue`.
- [x] Un test di architettura pinna il replace.
- [x] Il Dockerfile continua a costruire dal contesto root.

## Risoluzione

Aggiunto `replace github.com/Marcuss-ops/RenderingGen/queue => ../queue` con commento; `go mod tidy`; `go list -m` mostra il path locale; aggiunto `TestQueueDependencyUsesLocalModule`; il worker compila.
