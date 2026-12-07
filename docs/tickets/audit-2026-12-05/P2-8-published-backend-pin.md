# P2-8 — Il pin del backend pubblicato salta in CI

- **Priorità:** P2
- **Stato:** risolto (2026-12-07)
- **Owner canonico:** PipelineGen cliprender + worker

## Evidenze

renderinggen/internal/processor/published_backend_contract_test.go:39-50

## Fatto duplicato / rischio

L'enum cross-repo è copiato nel worker e il pin non gira nella CI standalone.

## Criteri di accettazione

- [x] Il pin gira in un job con il sibling o su una fixture vendored.
- [x] Uno skip non è l'unica prova.
- [x] Un rename rompe la build/test.

## Risoluzione

**Risolto nel workspace multi-repo.** Il test non richiedeva un `go.work` (che
questo workspace non usa) ma solo un modo per trovare il sibling: ora
`findWorkspaceRoot` cerca `refactored/` o `PipelineGen/` con `go.mod`, quindi il
pin gira davvero quando l'owner è presente.

Il pin cercava la dichiarazione solo in
`internal/capabilities/cliprender/backend.go`, dove oggi la costante è un alias
(`BackendChrononVulkan = kernelmedia.BackendChrononVulkan`) e il valore vive in
`internal/kernel/media/render_cache.go`: la ricerca ora è su tutto `internal/`
e segue la dichiarazione letterale ovunque sia stata spostata.

L'assenza della dichiarazione con il sibling presente è un `Fatalf`, non uno
skip: un rename rompe il test come richiesto; lo skip resta solo quando il
sibling non è nel checkout.

Evidenza (2026-12-07, workspace con sibling):

```
go test ./internal/processor/ -run TestPublishedBackend -v
--- PASS: TestPublishedBackendMatchesPipelineGenContract (0.41s)
--- PASS: TestPublishedBackendRequiresTheStrictNativeGate (0.00s)
```

Nessuna fixture vendored: il valore resta confrontato con l'owner.
