# P2-3 — Schema semantico in quattro posti

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** renderinggen/internal/overlay (SemanticSchema)

## Evidenze

renderinggen/internal/overlay/compiler.go:33; webphrase.go:160; cmd/camera-pan-demo/main.go:84; cmd/modernmap-demo/main.go:78

## Fatto duplicato / rischio

L'identità dello schema è un literal ripetuto.

## Criteri di accettazione

- [x] I tre producer usano `overlay.SemanticSchema`.
- [x] Nessun literal `overlay-plan.v1` resta nei producer di produzione (resta in fixture/golden e test).
- [x] I test dei demo passano.

## Risoluzione

I tre producer (`webphrase`, `camera-pan-demo`, `modernmap-demo`) usano `overlay.SemanticSchema`. Il literal resta solo in fixture/golden e commenti di test, dove è il dato del contratto, non una seconda definizione di produzione. Test: `go test ./internal/webphrase/... ./cmd/camera-pan-demo/... ./cmd/modernmap-demo/...`.
