# P3-4 — `StagingFinalize` rilegge e ricalcola l'hash

- **Priorità:** P3
- **Stato:** chiuso (accettato)
- **Owner canonico:** objectstore/internal/store

## Evidenze

objectstore/internal/store/staging.go:188,228

## Fatto duplicato / rischio

L'hash è calcolato due volte: in streaming e al commit.

## Criteri di accettazione

- [x] Il costo è documentato.
- [x] Un test di corruzione giustifica il rehash.
- [x] Nessuna rimozione senza evidenza.

## Risoluzione

**Accettato, nessuna modifica.** Il rehash è deliberato e documentato in `staging.go`: un crash, una scrittura parziale o un writer esterno possono lasciare byte che non corrispondono al digest incrementale, e installarli sotto l'indirizzo sbagliato è peggio di una lettura sequenziale al commit. `TestStagingFinalizeRehashesPendingBytes` copre la corruzione. Il costo è una lettura lineare dell'artefatto, non misurata perché dipende dalla dimensione.
