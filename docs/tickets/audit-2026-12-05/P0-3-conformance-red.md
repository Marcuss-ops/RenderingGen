# P0-3 — Gate di conformità rosso su HEAD

- **Priorità:** P0
- **Stato:** risolto
- **Owner canonico:** renderinggen/internal/architecture (gate) + owner delle violazioni

## Evidenze

renderinggen/internal/metricnames/metricnames.go:160; infra/systemd/renderinggen-artifact-keys-wrapper.sh:63; renderinggen/internal/architecture/*

## Fatto duplicato / rischio

La regola dichiarata e il codice reale divergono.

## Criteri di accettazione

- [x] `ChrononTimingSummaryBytes` eliminata o eccezione esterna documentata.
- [x] `go test ./internal/architecture/...` exit 0.
- [x] Nessuna entry aggiunta alla baseline.

## Risoluzione

Eliminata `ChrononTimingSummaryBytes`; il wrapper è stato corretto in P0-2. `go test ./internal/architecture/...` ora exit 0, senza entry in baseline.
