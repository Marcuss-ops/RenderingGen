# RG-AUD-01 — Profilo CPU/heap/mutex sotto carico sostenuto

- **Stato:** OPEN
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 13 (parziale)

## Evidenza

I profili raccolti vengono da un singolo test focalizzato del finalizer
(`MEASUREMENTS.md` §8):

| Profilo | Campione | Esito |
|---|---|---|
| CPU | 203 ms di wall, **10 ms campionati** | solo GC mark, nessun hotspot applicativo |
| Heap | 11,1 MB totali | `pprof.StartCPUProfile`, decode JSON, `allocm`, `motion.validateEntityPresentationCatalog`, `countryflags.load` |
| Mutex | 129 µs totali | solo unlock del runtime, nessuna contesa |

Il binario del worker non ha né flag di profiling né endpoint `pprof`:
`renderinggen/cmd/renderinggen/main.go` accetta solo `-config`. Non esiste
quindi un modo ripetibile per profilare il processo sotto carico reale.

## Perché è un problema

Un campione di 10 ms non distingue «questo percorso non ha hotspot» da «non
abbiamo guardato». Heap e mutex sono ancora meno significativi: 129 µs di
mutex su un test sequenziale non dicono nulla sulla contesa fra lane e pool
concorrenti, che è esattamente il modello del worker (prep pool, GPU lane, post
pool). Senza un profilo sotto carico non si può né giustificare un'ottimizzazione
né accorgersi di una regressione di allocazioni o di lock.

## Criteri di accettazione

- [ ] Esiste un carico ripetibile e documentato: almeno **200 job** di forma
      mista (overlay editoriale + assembly), con **≥ 4 worker concorrenti**,
      contro coda e objectstore isolati, non contro la coda viva.
- [ ] I profili si catturano con un comando nel repository, non a mano: o flag
      `-cpuprofile`, `-memprofile`, `-mutexprofile`, `-blockprofile` sul worker
      (default vuoto, nessun cambiamento di comportamento) oppure un harness di
      test con `-tags load`; la scelta è scritta nel ticket e nel README.
- [ ] CPU: almeno **30 s di campionamento** (o ≥ 10.000 campioni) e tabella
      `go tool pprof -top -cum` con percentuali e file:riga dei primi 10; se
      nessuna funzione applicativa supera una soglia dichiarata (es. 5% flat),
      il ticket lo dice esplicitamente invece di lasciare la tabella vuota.
- [ ] Heap: top 10 per `alloc_space` attribuiti a codice del repository,
      allocazioni per job e RSS di picco; confronto fra primo e ultimo quarto
      del carico per escludere una crescita monotona.
- [ ] Mutex/block: siti di contesa principali e attesa totale; se nessun sito
      supera l'1% dell'attesa, il ticket lo dichiara.
- [ ] Profili grezzi, comandi e contesto (host, Go, SHA del checkout, config
      worker) salvati in `docs/evidence/render-audit-20261203/`.
- [ ] Nessuna modifica di comportamento in produzione: i flag sono off di
      default e `make verify` resta verde.

## Non obiettivi

- Nessuna ottimizzazione e nessun numero di speedup: quello richiede i
  benchmark validi di RG-AUD-07 e un confronto `benchstat`.
- Nessun endpoint `pprof` esposto in rete: se si aggiunge, deve ascoltare solo
  su loopback e essere off di default, perché il worker non ha autenticazione
  HTTP.

## Verifica

```sh
make verify
# con il carico avviato e i flag attivi:
go tool pprof -top -cum cpu.pprof
go tool pprof -top -alloc_space heap.pprof
go tool pprof -top -contentions mutex.pprof
```

## Blocchi

Nessuno tecnico: il carico può girare sullo stack compose CI (backend
software) se il runtime GPU non è disponibile; il ticket deve però dichiarare
quale backend ha profilato.
