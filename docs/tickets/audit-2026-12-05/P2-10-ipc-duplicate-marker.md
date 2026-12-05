# P2-10 — Il reuse IPC si basa sul testo del daemon e sull'esistenza del file

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** protocollo IPC

## Evidenze

renderinggen/internal/chronon/ipc_render.go:237-253,310-320

## Fatto duplicato / rischio

Lo stato 'già completato' è inferito da una stringa e da os.Stat.

## Criteri di accettazione

- [x] Lo stato è un codice strutturato o il marker è coperto da un contratto.
- [x] Tutti gli output (segmenti inclusi) sono verificati.
- [x] Un file sbagliato non è accettato come successo.

## Risoluzione

Il marker testuale non è più l'autorità. Il contratto IPC prevede il segnale
strutturato `duplicate_completed`: nel path singolo è il campo `status` (o
`code`) del corpo JSON, nel batch è il campo `status` della voce. Un corpo JSON
è deciso esclusivamente dai suoi campi: un messaggio che contiene il vecchio
testo non riesce più ad assorbire un errore. Il marker storico `duplicate completed job_id` è **ritirato**: non autorizza
più il reuse, nemmeno con l'artefatto su disco, e produce un errore esplicito
che nomina lo status richiesto. Il runtime Chronon3d deve quindi emettere
`duplicate_completed`; in questo checkout il sibling non è presente e il pin
`chronon3d-runtime:0.1.0` non è verificabile, quindi il prerequisito di deploy
resta dichiarato qui.

La seconda metà del contratto resta fail-closed: `existingRenderArtifacts`
richiede output principale e ogni segmento presenti e non vuoti, e un segnale
duplicato senza tutti i byte è un errore esplicito (non un successo).
`TestExistingRenderArtifactsRequiresEveryOutput` copre segmento mancante e
vuoto; `TestIsDuplicateCompletedRenderReply` pinna il segnale strutturato e il
rifiuto del testo; `TestIPCClientRenderRejectsRetiredDuplicateTextEvenWithArtifact`
e `TestIPCClientRenderBatchRejectsRetiredDuplicateTextEvenWithArtifact`
dimostrano che il marker ritirato non riusa; gli altri test
`TestIPCClientRender*Duplicate*` coprono path singolo e batch.

Il contratto producer-facing con PipelineGen è aggiornato in `queue/README.md`
(replay idempotente e render duplicato) e in `README.md` (segnale IPC). Per
PipelineGen l'esito osservabile non cambia: il job completato espone lo stesso
artefatto certificato, un render già completato non diventa un fallimento e un
output parziale non diventa un successo.
