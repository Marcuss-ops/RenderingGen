# RG-AUD-14 — Decodifiche JSON best-effort assegnate a `_`

- **Stato:** DONE
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** analisi 2026-12-03 (follow-up dell'audit)

## Evidenza

`renderinggen/internal/chronon/telemetry.go` aveva tre errori di decodifica
assegnati a `_`:

- riga 80 (`TelemetrySchemaOf`): header di schema illeggibile;
- riga 597 (`ReadMediaReceipt`): proiezione opzionale `timing_ms`;
- riga 601 (`ReadMediaReceipt`): `probe_ms` legacy non numerico.

Il comportamento era documentato come best-effort, ma `_ =` non distingue una
decisione deliberata da un errore dimenticato, e non lascia trace nel codice.

## Correzione

- `TelemetrySchemaOf`: `if err := json.Unmarshal(...); err != nil { return "" }`
  con il commento che spiega perché lo schema vuoto significa «legacy».
- `ReadMediaReceipt`: se la proiezione `timing_ms` non decodifica, `Timing` resta
  nil (nessuna misura finta); un `probe_ms` legacy `null` o non numerico resta
  assente.
- Nessun cambio di comportamento osservabile: gli stessi input producono gli
  stessi valori.

## Criteri di accettazione

- [x] Nessun `_ = json.Unmarshal` non documentato nel package.
- [x] `go test ./internal/chronon` verde.

## Verifica

```sh
cd renderinggen
go test ./internal/chronon -count=1
rg '_ = json\.Unmarshal' internal/chronon
```
