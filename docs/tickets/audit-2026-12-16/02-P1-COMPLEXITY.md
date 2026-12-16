# Ridurre i 42 finding di complexity gate e sbloccare release

Stato: OPEN — remediation non implementata
Priorità: P1
SHA auditato: `6d0c64e35a400166390855c7c355c2b636a74132`
Fonte: https://github.com/Marcuss-ops/RenderingGen/actions/runs/49492251876

## Evidenza e impatto
Build queue e objectstore verdi, renderinggen fallisce python3 ../scripts/complexity_gate.py con 42 finding; Release integrity, publish e golden canary skipped.

## Procedura
1. Dal modulo renderinggen riprodurre python3 ../scripts/complexity_gate.py e archiviare report integrale con file, funzione, metrica, baseline e delta. Non dedurre 42 funzioni distinte dal conteggio.
2. Confrontare con docs/tickets/render-audit-2026-12-03 e assegnare ogni finding a ticket esistente o nuova remediation. Ordinare per violazione nuova, gravità e coupling.
3. Prima di ogni estrazione fissare test caratterizzanti per branch, errori, cancellation, effetti, overlay e finalizer. Estrarre funzioni coese con input/output tipizzati; evitare wrapper pass-through e baseline alzate per convenienza.
4. Per il commit effect-stack aggiungere test matrice sorgente singola senza effetti, sorgente con effetti, overlay e risultato divergente: prediction e certify devono concordare; reverse mismatch fail-closed.
5. Eseguire gate dopo ogni batch, go test ./... nei tre moduli, fixture/FFmpeg e golden; ripetere build e release integrity. Pubblicare solo dopo gate verde e registrare SHA/digest; non forzare publish.

## Definition of done
- [ ] Zero finding non approvati, nessuna regressione compositing, release integrity e golden canary eseguiti e verdi.
- [ ] Allegare SHA, comandi e log; aggiornare stato soltanto con evidenza.

## Rollback
Revert con nuovo commit in caso di regressione; non riscrivere main né disabilitare gate.
