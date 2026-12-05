# P3-11 — Il blur della catena cumulativa è letto solo dal primo layer

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** processor/cumulative_snapshot.go (validazione della catena)

## Evidenze

renderinggen/internal/processor/cumulative_snapshot.go:74-77
(`blurPx := chain[indices[0]][0].CumulativeSnapshotBlurPx`)
renderinggen/internal/processor/cumulative_snapshot.go:258-281
(`installCumulativeSnapshots` usa `chain[index][0].CumulativeSnapshotEndFrame`)
renderinggen/internal/overlay/chain_compile.go:242-245 (il compiler scrive oggi
lo stesso `cumulativeBlurPx` su tutti i layer)

## Fatto duplicato / rischio

Il contratto interno della catena ha cinque campi per layer
(`ChainID`, `SegmentIndex`, `StartFrame`, `EndFrame`, `StableFrame`, `BlurPx`).
La validazione controlla la coerenza di `StartFrame`/`EndFrame` su **tutti** i
layer del segmento (righe 84-92), ma `BlurPx` viene letto solo dal primo layer
del primo segmento, e `EndFrame` solo dal primo layer di ogni segmento
(`installCumulativeSnapshots`).

Oggi `chain_compile.go` scrive un blur uniforme, quindi il valore non diverge e
il comportamento è corretto. Il difetto è latente: un futuro emitter (o una
modifica al compiler) che produca blur diversi per layer — per esempio un testo
che resta nitido mentre l'immagine sfuma — viene accettato in ingresso,
ignorato in render, e non produce né errore né log. È esattamente la classe
"campo accettato ma non letto" che il contratto dovrebbe rifiutare.

## Perché è un problema architetturale

Il campo è presentato come proprietà del layer nel modello (`plan_model.go:219`)
ma è di fatto proprietà della catena, letta una volta. Due proprietari dello
stesso valore senza una regola che imponga l'uguaglianza significa semantic
drift silenzioso: il piano dice una cosa, i byte ne producono un'altra, e nessun
gate se ne accorge.

## Intervento consigliato

Scegliere una delle due direzioni e dichiararla:

- **uniforme:** validare che ogni layer della catena abbia lo stesso
  `BlurPx`/`EndFrame` del primo (errore esplicito se diverge), come già si fa
  per il timing; oppure
- **per-layer:** onorare il valore del layer nella `snapshotLayer` generata.

Nel dubbio la prima è la più fedele al comportamento attuale e non cambia byte.

## Criteri di accettazione

- [x] Un layer con `BlurPx` diverso dal resto della catena produce un errore di
      preparazione (o viene onorato, se si sceglie l'altra direzione).
- [x] La regola è documentata sul campo in `plan_model.go`.
- [x] Il test delle catene a cinque stadi resta verde.

## Risoluzione

La direzione scelta è **uniforme**: `validateCumulativeChain` (estratto in P2-12)
confronta il `CumulativeSnapshotBlurPx` di **ogni** layer di **ogni** segmento
con quello della catena e fallisce con un errore che nomina layer, segmento,
valore trovato e valore atteso. `EndFrame` era già validato su tutti i layer
del segmento; ora la stessa funzione risolve `start`/`end`/`stable` una volta e
le altre fasi leggono quei valori, quindi non esiste più una seconda lettura da
`layers[0]`. Il campo in `plan_model.go` dichiara che il blur appartiene alla
catena.

`TestCumulativeChainRejectsPerLayerBlurDivergence` copre 12px vs 24px; i test
delle catene restano verdi.

## Rischio di regressione

**Basso.** Nessun piano di produzione attuale porta valori divergenti (il
compiler li rende uniformi).
