# [P0] Capability reali per ciascun daemon IPC: 3 socket non equivalgono a 3 GPU lane sane

**Baseline:** a615af4. **Stato:** aperto; verifica runtime necessaria.
**Issue:** [#2](https://github.com/Marcuss-ops/RenderingGen/issues/2)

## Evidenza sullo SHA a615af4
`renderinggen/cmd/renderinggen/bootstrap.go` costruisce spread IPC con `RenderSockets()` e GPULanes, usa il primo socket per assembly/prefetch e pubblica capabilities da `probe.Capabilities` del binario CLI locale, poi `RequireReleaseBuild`. `renderinggen/internal/chronon/capabilities.go` dichiara BuildSHA informativo, non enforce. Questo prova che la dichiarazione locale non è di per sé prova della revisione e capacità dei tre processi daemon. Verificare eventuali controlli per-socket già presenti prima di aggiungerne altri. L'audit PipelineGen risoluzione 02/10 registra parità 3/3 a riposo, non sotto carico.
## Implementazione
1. Inventariare handshake IPC di ogni socket, processo, build SHA/type, protocol version, backend, device, encoder e capability. Riutilizzare la dichiarazione canonica Chronon (non secondo detector Go); aggiungere al protocollo solo campi mancanti con compatibilità esplicita. Distinguere CLI snapshot da daemon runtime.
2. Verificare all'avvio unicità endpoint, readiness e compatibilità di ciascuna lane. Se una lane è down/mismatch, policy esplicita: fail closed oppure pubblicare solo capacità/slot realmente disponibili e riconciliare producer. Vietato dichiarare 3 slot se 2 servono. Routing health-aware, retry bounded con idempotenza e no re-claim duplicato. Nessun fallback software per gpu_only.
3. Esportare per socket SHA, build type, readiness, last check, active jobs e reason; distinguere capacità statiche e temporanea disponibilità. Verificare assembly/prefetch sul primo socket e definire failover solo se il contratto lo consente. Aggiornare readiness e queue registration in modo atomico.
4. Test fake IPC: socket A Release, B Debug o SHA drift, C down, socket duplicati, recovery in corso, lease expiry/cancel. `go test ./renderinggen/internal/chronon/... ./renderinggen/cmd/renderinggen/... -count=1` dal root (adattare cwd al go.mod effettivo). Test di integrazione producer/queue con 3 lane.
## Chiusura
Canary post-deploy con tre render simultanei, SHA per daemon, parità slot/admission, zero job su lane non pronta; staccare un socket in staging e verificare degradazione/recovery. Allegare config digest, log e artifact hash; rollback a 2 lane coordinato col producer. Non confondere `doctor` del CLI con handshake dei daemon.
