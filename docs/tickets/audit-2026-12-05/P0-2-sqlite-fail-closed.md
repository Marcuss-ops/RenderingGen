# P0-2 — Il wrapper ingoia gli errori SQLite e produce un export incompleto

- **Priorità:** P0
- **Stato:** risolto
- **Owner canonico:** queue/cmd/artifact-keys (exporter unico) o wrapper fail-closed

## Evidenze

infra/systemd/renderinggen-artifact-keys-wrapper.sh:63-69; renderinggen-artifact-keys.service:17

## Fatto duplicato / rischio

Le sorgenti del reference set sono note solo al wrapper; il file non dichiara completezza.

## Criteri di accettazione

- [x] `VELOX_LEDGER_DATA_DIR` è obbligatoria e verificata.
- [x] `sqlite3` assente o DB illeggibile è un errore, non uno skip.
- [x] Il path home hardcoded è rimosso.

## Risoluzione

Rimosso il path home; `VELOX_LEDGER_DATA_DIR`, directory, `sqlite3`, presenza di almeno un DB e lettura di ogni DB sono ora fail-closed. `bash -n` verde; il gate non segnala più il path hardcoded.
