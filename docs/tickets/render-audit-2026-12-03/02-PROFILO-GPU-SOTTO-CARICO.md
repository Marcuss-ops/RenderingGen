# RG-AUD-02 — Profilo GPU su render ripetuti

- **Stato:** OPEN
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 13 (parziale)

## Evidenza

Un solo canary reale è stato eseguito
(`TestEditorialEntityAttachmentRenderCanary`, 2026-12-03):

- **9,24 s** di wall time;
- **~5,5 GiB** di VRAM;
- utilizzo GPU campionato **0–6%** con intervallo di 1 s.

`MEASUREMENTS.md` §8 lo dice già: prova che il percorso Vulkan funziona su
questo host, non è una misura di throughput. Lo stack Docker CI usa
`CHRONON_DAEMON_BACKEND: software` (`infra/docker/docker-compose.ci.yaml`),
quindi non produce un profilo GPU.

## Perché è un problema

Un render di 9 secondi non mostra né il regime stazionario né una possibile
crescita di memoria fra render successivi. Il profilo CPU/GPU per frame, il
picco di VRAM e l'eventuale leak di risorse Vulkan sono proprio le grandezze che
cambiano il dimensionamento delle lane (`gpu_lanes` 2/3 nei profili
`check-gpu-lanes`) e che oggi non sono misurate.

## Criteri di accettazione

- [ ] Almeno **20 render sequenziali** dello stesso workload su RTX A4000 con
      backend nativo (`chronon3d_cli`), sampling `nvidia-smi dmon` a intervallo
      **≤ 250 ms**.
- [ ] Per ogni render: wall time, VRAM di picco, VRAM a fine render, utilizzo
      GPU/SM p50 e p95, esito.
- [ ] Confronto primo 5 vs ultimo 5 render: la VRAM a fine render non cresce
      oltre una soglia dichiarata; se cresce, il ticket diventa un bug di
      risorsa con il grafico allegato.
- [ ] Almeno un secondo workload con geometria o durata diversa (es. 1080p 150
      frame vs 240 frame), oppure motivazione scritta del perché non è
      disponibile.
- [ ] Evidenza grezza (CSV dei campioni, comandi, versione driver/Chronon) in
      `docs/evidence/render-audit-20261203/`.
- [ ] Il ticket dichiara esplicitamente che la misura è **single-host** e non
      sostituisce RG-AUD-04.

## Verifica

```sh
nvidia-smi dmon -s pucm -d 1 -o DT > gpu-samples.csv &
CHRONON_BIN=/usr/local/bin/chronon3d_cli \
  go test -tags certification -run '^TestEditorialEntityAttachmentRenderCanary$' \
  -count=20 ./internal/overlay
```

## Blocchi

Richiede l'host con GPU e il runtime Vulkan; sul solo backend software il
ticket non può chiudersi.
