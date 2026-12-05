# P2-4 — Fallback della execution policy nel worker

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** queue/internal/model (DerivedExecutionPolicy)

## Evidenze

renderinggen/internal/processor/gpu_execution_policy.go:222-227; queue/internal/model/model.go:298-310

## Fatto duplicato / rischio

Il default `gpu_preferred` è definito due volte.

## Criteri di accettazione

- [x] Il worker usa la funzione canonica o un alias esportato da queue.
- [x] Nessun default locale duplicato.
- [x] I test della policy matrix passano.

## Risoluzione

`client.DerivedExecutionPolicy` è l'unica derivazione; `model` la espone e il worker la usa tramite `internal/queue`. `TestDerivedExecutionPolicy` copre omissione, `true`, `false` e il valore durevole esplicito che vince. La policy matrix del processor resta verde.
