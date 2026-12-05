# P2-15 — `config.yaml` dichiara `gpu_lanes == len(socket_paths) == 3` ma il valore è 2

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** renderinggen/config.yaml (i valori) + `scripts/check_gpu_lane_profiles.py` (la coerenza)

## Evidenze

renderinggen/config.yaml:18 (`gpu_lanes: 2`)
renderinggen/config.yaml:60-70 (commento: "three daemons … with gpu_lanes ==
len(socket_paths) == 3", poi tre `socket_paths`)
renderinggen/internal/config/lane_parity.go:31-72 (regola lanes-per-socket)
docs/tickets/audit-2026-12-05/P2-9-gpu-lane-expected.md (il gate legge i YAML,
non i commenti)

## Fatto duplicato / rischio

Il commento sopra `socket_paths` afferma una relazione — 3 lane, 3 socket, 3
daemon, una lane per daemon — che il valore alla riga 18 contraddice: 2 lane su
3 socket. Con `lanes_per_socket = ceil(2/3) = 1`, due sole lane possono essere
attive; il terzo daemon viene comunque avviato dal deployment e resta residente
(VRAM occupata) senza aggiungere throughput concorrente.

Il commento è la traccia di una decisione precedente: poche righe sopra, lo
stesso file documenta il cambio "2026-11-22: 3 -> 2" fatto dopo l'OOM
`vmaCreateImage failed VkResult=-2` con tre sessioni GPU. Chi legge il commento
sulla topologia per "ripristinare la configurazione certificata" alza
`gpu_lanes` a 3 e riapre esattamente l'OOM che il cambio a 2 ha chiuso.

`check_gpu_lane_profiles.py` non può vedere il problema: confronta i valori
YAML, non la prosa, e i profili `native`/`docker` sono coerenti a 2.

## Perché è un problema architetturale

È documentazione che porta un operatore a una decisione architetturale
sbagliata, sul parametro che il repository stesso descrive come causa di un
fallimento totale della lane nativa (nessun fallback software in strict mode).
Il fatto "quanti daemon, quante lane" ha già tre proprietari (YAML, commento,
gate Python); il commento è quello non verificato.

## Intervento consigliato

Riscrivere il commento perché descriva la topologia **reale** (`gpu_lanes: 2`,
tre socket, una lane per socket, il terzo daemon non aumenta la concorrenza) e
spostare la spiegazione storica in una sola riga con il riferimento al ticket.
Se la topologia a 3 daemon non è più voluta, rimuovere il terzo socket; se è
voluta, dire perché resta residente.

## Criteri di accettazione

- [x] Il commento non contiene un valore diverso da quello della chiave.
- [x] La relazione lane/socket/daemon è descritta una volta sola.
- [x] `python3 scripts/check_gpu_lane_profiles.py` resta verde.

## Risoluzione

Il commento sopra `socket_paths` descrive ora la topologia reale: tre daemon
avviati dal deployment, `gpu_lanes: 2` per il limite VRAM documentato alla
chiave `worker.gpu_lanes`, `LanesPerSocket(2, 3) = 1` quindi al più due render
concorrenti su socket liberi, terzo daemon come headroom e non come throughput.
È esplicitato che alzare `gpu_lanes` a `len(socket_paths)` riapre
`VK_ERROR_OUT_OF_DEVICE_MEMORY`. Valori e lista socket non sono cambiati.

## Rischio di regressione

**Basso.** Il commento non è letto dal runtime; l'eventuale rimozione del terzo
socket è una modifica di deployment e va fatta a parte.
