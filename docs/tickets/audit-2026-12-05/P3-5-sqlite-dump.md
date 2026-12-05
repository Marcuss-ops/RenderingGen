# P3-5 — Il wrapper fa `.dump` di ogni SQLite ogni 30 minuti

- **Priorità:** P3
- **Stato:** chiuso (accettato)
- **Owner canonico:** queue/cmd/artifact-keys

## Evidenze

infra/systemd/renderinggen-artifact-keys-wrapper.sh:66-67

## Fatto duplicato / rischio

L'estrazione è O(DB) e over-inclusiva.

## Criteri di accettazione

- [x] Il costo è documentato (`.dump` O(DB), over-inclusivo per scelta).
- [x] Nessun hash valido viene perso.
- [x] Il timer resta sotto la finestra di protezione.

## Risoluzione

**Accettato, nessuna modifica di codice.** Il wrapper documenta che `.dump` è O(database), estrae ogni token da 64 hex e sovra-include: una lista di colonne dovrebbe inseguire lo schema PipelineGen, mentre l'over-inclusione può solo conservare byte più a lungo, mai cancellare un oggetto referenziato. Il timer resta 30 minuti; la finestra di protezione del GC è 1h (default `-referenced-max-age` / `OBJECTSTORE_REFERENCED_MAX_AGE`), quindi il refresh resta sotto la finestra. Verificato in `docs/operations/artifact-lifecycle.md` §export (30m dentro 1h) e §sweeps (il timer 30m è la cadenza raccomandata).
