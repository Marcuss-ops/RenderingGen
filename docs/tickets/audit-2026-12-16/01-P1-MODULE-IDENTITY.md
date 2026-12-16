# Rendere il modulo Queue pubblicabile e il checkout coerente

Stato: OPEN — remediation non implementata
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
- [ ] Gate standalone verde, modulo esterno consumabile, worker usa la versione attesa e workspace locale non altera il contratto pubblicato.
- [ ] Allegare SHA, comandi e log; aggiornare stato soltanto con evidenza.

## Rollback
Revert con nuovo commit in caso di regressione; non riscrivere main né disabilitare gate.
