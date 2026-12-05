# P2-12 — Le catene cumulative fanno sei passate full-frame per segmento in una funzione da CC 53

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** processor/cumulative_snapshot.go

## Evidenze

renderinggen/internal/processor/cumulative_snapshot.go:27-214 (funzione), 146-198
(passate sui frame), 219-248 (`straightAlphaRGBA8`, `math.Pow` per canale)

Misure riproducibili (versioni pinnate nel `Makefile`):

```
gocyclo  -over 20  → 53  processor (*Processor).materializeCumulativeSnapshotChains
gocognit -over 25  → 122 processor (*Processor).materializeCumulativeSnapshotChains
```

## Fatto duplicato / rischio

La funzione unisce quattro responsabilità (raggruppamento/validazione delle
catene, rendering dei prefissi, conversione colore, verifica del PNG) e per ogni
segmento esegue sei passate sull'intero frame:

1. `os.ReadFile(rawPath)` — buffer RGBA completo (146);
2. `straightAlphaRGBA8`: nuova `image.NRGBA` + `copy` + loop per-pixel con due
   `math.Pow` per canale sui pixel semitrasparenti (219-248);
3. `png.Encode` (166);
4. `png.Decode` del PNG appena scritto (172);
5. scansione per-pixel di tutto il decoded solo per sapere se esiste almeno un
   pixel opaco e almeno uno trasparente (178-196);
6. `os.ReadFile(physicalPath)` per ricalcolare lo hash (198).

A 1920×1080 sono ~8,3 MB per buffer, due immagini decodificate vive insieme
(~25 MB) e ~12 milioni di `math.Pow` per segmento; il costo cresce in modo
lineare con il numero di segmenti della catena. La `math.Pow` è una funzione
transcendente usata per una conversione sRGB→lineare→sRGB che ammette una LUT a
256 entry (o, per il solo unpremultiply, una divisione in spazio non lineare già
sufficiente se si documenta l'approssimazione).

## Perché è un problema architetturale

È lavoro CPU/I/O nel percorso di **prepare**, cioè davanti alla GPU: aumenta la
latenza prep→lane e la pressione sul GC/heap del worker che deve restare sotto
`GOMEMLIMIT`, esattamente la classe di costo che le altre fasi del prepare hanno
già eliminato (compile unica, resolve streamato). La funzione è anche il punto in
cui un errore di tre righe (indice, timing, alpha) non è più verificabile per
lettura: la copertura attuale è un test GPU opt-in.

## Intervento consigliato

Estrarre le sotto-fasi già distinte in funzioni con un contratto ciascuna:
`collectCumulativeChains` (validazione/timing), `renderChainPrefix` (render +
verifica dimensione), `encodeStraightAlphaPNG` (LUT sRGB al posto di `math.Pow`),
`hashPublishedSnapshot` (una sola lettura, riusando il buffer se possibile).
Evitare il `png.Decode` di verifica: la scansione alpha si può fare sul buffer
RGBA prima dell'encode, e la dimensione è già nota dal contratto del sink raw.
Nessuna di queste modifiche cambia il contratto su disco.

## Criteri di accettazione

- [x] `materializeCumulativeSnapshotChains` scende sotto CC 20 / CCog 25.
- [x] Una sola lettura del frame RGBA e una sola immagine decodificata viva per
      segmento.
- [x] La verifica "non tutto opaco / non tutto trasparente" avviene sul buffer
      raw, non su un PNG ri-decodificato.
- [x] Il test delle catene resta verde e il canary GPU opzionale invariato.

## Risoluzione

La funzione è stata divisa per fase: `collectCumulativeChains`
(raggruppamento + metadata per-layer), `validateCumulativeChain` (indici
contigui, timing coerente, blur di catena, finestra stabile),
`renderCumulativeChain`/`renderCumulativePrefix` (render del prefisso e
pubblicazione), `writeSnapshotPlan`, `verifySnapshotFrame`,
`verifySnapshotAlpha`, `writeStraightAlphaPNG` e `clearCumulativeSnapshotMetadata`
(un solo posto che conosce l'intero set di annotazioni).

Passate per segmento: **una** lettura del frame raw, **zero** PNG decodificati.
La verifica alpha legge il buffer raw; la dimensione è dimostrata dal contratto
`width*height*4`. Il PNG viene hashato mentre `png.Encode` scrive (`io.MultiWriter`
+ contatore), quindi non c'è più la rilettura del file per `storage.Hash`; il
digest è lo stesso `sha256` di `storage.Hash`, e `counter.n` sostituisce
`len(data)` in `inputBytes`.

`straightAlphaRGBA8` è rimasta **byte-identica** (nessuna LUT): una tabella
cambierebbe l'arrotondamento e quindi gli hash content-addressed dei PNG già
pubblicati. La LUT resta un'ottimizzazione separata, con un test di hash pinnato.

Misure dopo la bonifica (stesse versioni pinnate): la funzione non compare più
in `gocyclo -over 10` né in `gocognit -over 15` (prima 53 / 122); il residuo più
alto del file è `validateCumulativeChain` a CC 17 / CCog 24.

## Rischio di regressione

**Medio.** Il percorso produce asset content-addressed inclusi nel package: un
cambio di byte del PNG cambia gli hash. L'encoding è rimasto invariato proprio
per questo; `TestPrepareMaterializesCumulativeSettledPNGSnapshots`,
`TestCumulativeChainRejectsPerLayerBlurDivergence` e il canary GPU restano verdi.
