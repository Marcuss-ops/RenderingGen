# P2-11 — `prepare_asset_resolve_ms` somma durate concorrenti e supera il totale

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** processor/prepare_stages.go (`materializePrepareAssets`)

## Evidenze

renderinggen/internal/processor/prepare_stages.go:240-259
renderinggen/internal/workspace/workspace.go:356-396

## Fatto duplicato / rischio

`materializePrepareAssets` accumula `totalResolveDur += rDur` dentro il resolver
passato a `ws.MaterializePaths`, che esegue fino a 12 worker concorrenti sullo
stesso resolver. Poi registra la fase con
`st.record(metricnames.PrepareAssetResolveStem, time.Now().Add(-totalResolveDur))`.

`record` (pipeline.go:100-107) calcola `time.Since(start)`: la durata registrata
non è il tempo di parete della fase, è la **somma delle durate per-asset**. Con N
asset risolti in parallelo il valore può essere N volte la fase reale, e lo
`start` sintetico cade nel passato. Nel ledger/`/metrics` questo produce:

- `prepare_asset_resolve_ms` non additiva rispetto a `prepare_total_ms` (e può
  superarlo);
- una fase che dichiara di essere iniziata prima di `prepare_total`;
- un valore che cresce con la concorrenza del resolver, non con la lentezza
  dell'object store, quindi non è confrontabile tra host con worker diversi.

Il `sync.Mutex` su `resolvedSizesMu` è corretto per la mappa, ma viene preso due
volte per asset (mappa + somma) sul percorso di materializzazione.

## Perché è un problema architetturale

Le decisioni di dimensionamento del data-plane (lane GPU, worker di prep,
`l2_max_bytes`) sono lette da queste fasi; una fase gonfiata dal parallelismo
sposta il collo di bottiglia dichiarato verso l'asset resolve e può far
aumentare memoria/cache per un costo che non esiste. È una violazione SSOT
temporale: il "tempo della fase" esiste in due definizioni (somma delle unità vs
tempo di parete) e solo una è quella che il resto del ledger presume.

## Intervento consigliato

Cronometrare la fase **fuori** dal resolver (una `phaseStart` prima di
`MaterializePaths`, una `st.record` dopo) e tenere `totalResolveDur` solo come
contatore diagnostico separato (es. `prepare_asset_resolve_cpu_ms`), oppure
rimuoverlo. Il resolver resta responsabile della sola mappa delle dimensioni.

## Criteri di accettazione

- [x] `prepare_asset_resolve_ms` è misurato come tempo di parete della fase.
- [x] Nessuna metrica di fase può superare `prepare_total_ms`.
- [x] Il resolver non accumula durate condivise sotto lock.

## Risoluzione

`materializePrepareAssets` ora apre il cronometro una sola volta, prima di
`ws.MaterializePaths`, e registra la fase con `st.record(..., resolveStart)`:
la durata è l'intervallo di parete, la stessa base di `prepare_total`. La somma
`totalResolveDur` è stata rimossa insieme alle sue due prese di lock; il
resolver pubblica solo la mappa delle dimensioni. Il resolver è un parametro di
`materializeAssetsWith` (il percorso di produzione passa
`resolveAssetStreaming`), così il test può pinnare il contratto senza un object
store reale. `TestPrepareAssetResolvePhaseIsWallClock` risolve 8 asset da 20 ms
in parallelo e fallisce sia se la fase supera il proprio intervallo di parete
sia se registra la somma (160 ms).

## Rischio di regressione

**Basso.** Cambia solo la sorgente del cronometro; nessun percorso di
correttezza del job (le dimensioni risolte restano le stesse).
