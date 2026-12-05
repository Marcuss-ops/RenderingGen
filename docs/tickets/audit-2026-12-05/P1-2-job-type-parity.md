# P1-2 — `job_type`: PostgreSQL normalizza/rifiuta, memory accetta tutto

- **Priorità:** P1
- **Stato:** risolto
- **Owner canonico:** queue/internal/model + queue/client

## Evidenze

queue/internal/repository/postgres/repository.go:48,235,332; memory/repository.go:326-380; client/client.go:139-149; processor/validator.go:57-100

## Fatto duplicato / rischio

Il vocabolario e la normalizzazione di `job_type` vivono in un solo backend.

## Criteri di accettazione

- [x] `NormalizeJobType`/`ValidateJobType` vivono nel modello.
- [x] PostgreSQL e memory li chiamano entrambi.
- [x] Un test tabellare prova la parità dei backend.

## Risoluzione

Aggiunti `client.IsKnownJobType`, `client.ValidateJobMetadata` e `model.NormalizeJobType`; PostgreSQL delega al modello mantenendo il contatore, memory normalizza su Submit/SubmitBatch/Idempotent; il worker rifiuta un tipo non vuoto sconosciuto. Test modello, memory e policy verdi.
