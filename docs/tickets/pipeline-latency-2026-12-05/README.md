# Latenza della pipeline — ticket 2026-12-05

**Origine:** analisi dei job del worker del 2026-12-04
(misure in
[`measurements.md`](../../evidence/pipeline-latency-20261205/measurements.md)).
I tre interventi attaccano le voci di costo misurate: lane wait 72,0% del wall
cumulato, post 3,4% (di cui decodifica sampled 51,9%), prepare 0,1%.

**Regola:** un ticket per intervento. Si chiude solo con il criterio eseguito
sullo stesso working tree e l'evidenza allegata; un criterio non raggiungibile
resta non spuntato con il motivo scritto accanto. Nessun ticket dichiara uno
speedup senza la misura che lo sostiene.

| ID | Intervento | Priorità | Stato | Costo misurato |
|---|---|---|---|---|
| RG-LAT-01 | Una sola decodifica per artefatto | P2 | **chiuso** (2026-12-07) | 146,1 s di sample su 101 finalizzazioni; sotto 10 s una decodifica completa costa meno delle tre passate |
| RG-LAT-02 | Ammissione alla GPU legata alla lane | P1 | **chiuso** (2026-12-07) | 94,4 min di lane wait (72,0% del wall cumulato) |
| RG-LAT-03 | Un solo finalizer per artefatto | P2 | implementato offline (2026-12-07); replay live aperto (criterio 6: zero traffico dal deploy) | 57,4 s di canonical pass + probe/count/decode ripetuti |

**Stato del repository al 2026-12-07:** RG-LAT-01 chiuso nel codice con il
benchmark di crossover allegato
([`decode-mode-benchmark.md`](../../evidence/pipeline-latency-20261205/decode-mode-benchmark.md));
RG-LAT-02 è chiuso: ammissione lane-owned, lookahead configurabile, metriche
idle/ready/render con il beat dell'intervallo aperto, test del lease oltre il
TTL e replay della finestra reale 2026-12-07 00:00–11:52Z (43 `render_segment`,
2 run) allegato a `measurements.md`;
RG-LAT-03 ha il seam unico di verifica, una sola passata di decodifica per
artefatto e la metrica `artifact_decode_passes` con test offline; resta aperto
il replay di 3 job reali (criterio 6), che non è eseguibile in assenza di
traffico: il worker gira sul binario nuovo dal `12:57:53Z` del 2026-12-07 senza
nessun `render_segment` da allora. Nessun criterio live è stato eseguito in
questa verifica: il beneficio di RG-LAT-01 va ri-misurato sull'immagine del
worker, perché l'host di sviluppo ha riprodotto la direzione ma non l'ampiezza
del costo dichiarato nel ticket.

## Ordine consigliato

1. **RG-LAT-02** — è la quota più grande e produce la scomposizione
   attesa/occupazione che serve per decidere lane, daemon o lookahead. Senza
   quella misura ogni cambio di `gpu_lanes` resta un'ipotesi.
2. **RG-LAT-01** — isolato e poco rischioso; il benchmark di crossover è
   indipendente da RG-LAT-02.
3. **RG-LAT-03** — strutturale: arriva dopo RG-LAT-01, così l'asserzione sul
   numero di passate ha un solo punto di decisione da testare.

## Perimetro

Questi ticket non cambiano la topologia certificata e non alzano `gpu_lanes`.
L'eventuale passaggio a 2 lane resta subordinato all'A/B VRAM descritto in
`RG-LAT-02`, non è un prerequisito di nessuno dei tre.
