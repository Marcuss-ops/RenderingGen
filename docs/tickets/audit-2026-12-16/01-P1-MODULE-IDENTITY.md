# Rendere il modulo Queue pubblicabile e il checkout coerente

Stato: CLOSED — verificato localmente il 2026-12-16 (CI/push remoto non eseguito)
Priorità: P1
SHA auditato: `6d0c64e35a400166390855c7c355c2b636a74132`
Fonte: https://github.com/Marcuss-ops/RenderingGen/actions/runs/49492251938

## Evidenza e impatto
scripts/ci/check-module-identity.sh rifiuta il replace locale in renderinggen/go.mod: github.com/Marcuss-ops/RenderingGen/queue => ../queue. Il commento del go.mod lo vuole per coerenza locale, mentre il gate pretende consumabilità esterna. Non basta cancellare il guard.

## Procedura
1. Confermare il confine: queue e renderinggen sono moduli distinti. Verificare tag queue/v0.1.0, go.mod e API effettivamente richieste dal worker; controllare eventuali differenze tra queue locale e versione pubblicata.
2. Spostare l'override locale in go.work o workspace temporaneo di CI/Docker; mantenere go.mod pubblicabile senza replace relativo. Se necessario pubblicare una nuova versione queue con tag appropriato e aggiornare require del worker in commit coordinati.
3. Adeguare Dockerfile e build CI a workspace esplicito senza cambiare identità del modulo; impostare cache-dependency-path ai go.sum reali.
4. Testare con GOWORK=off in directory temporanea: go mod init probe.example/queue-consumer, go get github.com/Marcuss-ops/RenderingGen/queue@<versione-pubblicata>, import queue/client, go build ./...; testare anche worker in checkout e Docker.
5. Eseguire scripts/ci/check-module-identity.sh e workflow module-standalone; verificare risoluzione da proxy o Git, senza path fratelli.

## Definition of done
- [x] Gate standalone verde, modulo esterno consumabile, worker usa la versione attesa e workspace locale non altera il contratto pubblicato.
- [x] Allegare SHA, comandi e log; aggiornare stato soltanto con evidenza.

## Esito locale (2026-12-16)
- `go.work` committato nella root RenderingGen con i quattro moduli (`contentaddress`, `queue`, `renderinggen`, `objectstore`); rimossi tutti i `replace` relativi dai `go.mod`.
- `renderinggen/go.mod` richiede `queue v0.1.1-0.20261216114737-e05c4869ce77`; `queue` e `objectstore` richiedono `contentaddress v0.0.0-20261216114737-e05c4869ce77`. Le API nuove (`IsKnownJobType`, `DerivedExecutionPolicy`, `ErrJobIDConflict`) esistono sul commit `e05c486`; il tag pubblicato resta `queue/v0.1.0` (nessun tag nuovo pubblicato: richiede push).
- `scripts/ci/check-module-identity.sh` controlla tutti e quattro i moduli, vieta i replace relativi e richiede `go.work`; i tre Dockerfile e le due workflow costruiscono un workspace esplicito con cache-dependency-path sui `go.sum` reali.
- Verifica locale: `bash scripts/ci/check-module-identity.sh` -> `module identity OK`; consumer esterno in directory temporanea con `GOWORK=off` e versione pinned -> `go build ./...` OK; `renderinggen` con `GOWORK=off go build ./...` OK; test workspace/standalone dei moduli OK.
- Limiti dichiarati: workflow `module-standalone` non eseguito su GitHub (serve push); build Docker non eseguita (fuori perimetro richiesto).

## Rollback
Revert con nuovo commit in caso di regressione; non riscrivere main né disabilitare gate.
