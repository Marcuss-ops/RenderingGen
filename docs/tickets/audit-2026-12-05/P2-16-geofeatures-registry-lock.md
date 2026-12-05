# P2-16 — `geofeatures.DefaultRegistry` nasconde l'errore e tiene un lock globale durante il parse

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** geofeatures (risoluzione) + composition root del worker (diagnostica)

## Evidenze

renderinggen/internal/geofeatures/geofeatures.go:143-176 (lock globale, env,
`LoadDir`)
renderinggen/internal/processor/processor.go:332-336 (`opts.GeoRegistry, _ =
geofeatures.DefaultRegistry()`)
renderinggen/internal/overlay/compiler.go:130-135 (`registry, _ :=
geofeatures.DefaultRegistry()`)

## Fatto duplicato / rischio

Due problemi nello stesso punto:

1. **Errore scartato.** Entrambi i chiamanti ignorano il secondo valore. Se
   `CHRONONTEMPLATE_CATALOG` non è impostato o il file manca, il processor
   ottiene un registry `nil` e nessun log; il job mappa fallisce molto più tardi
   con un `ErrNotFound`/errore di compilazione che non nomina la variabile
   d'ambiente mancante. La validazione è posticipata dal boundary (costruzione)
   al punto più profondo del runtime.
2. **Lock globale attorno a I/O pesante.** `DefaultRegistry` prende
   `defaultRegistryMu` e, se il registry non è ancora in cache, esegue
   `LoadDir`→`LoadNaturalEarth` (apertura e parse del GeoJSON Admin-0 completo)
   **dentro** la sezione critica. Un fallimento non viene cacheato (per scelta
   documentata), quindi ogni chiamata successiva ripete il parse completo sotto
   lo stesso lock. Il costo è per-costruzione del processor / per-compilazione
   legacy, non una tantum in caso di misconfigurazione.

Il commento in `processor.go` dice che "the worker always injects the registry
it validated at boot": è vero per il worker, ma i comandi e i test che
costruiscono un `Processor` senza iniezione cadono nel ramo silenzioso.

## Perché è un problema architetturale

È un classico fallback che crea una seconda modalità di funzionamento: registry
iniettato (validato a boot, errori espliciti) vs registry globale lazy (errore
inghiottito, lock condiviso, parse ripetuto). Lo stesso fatto — "il catalogo
Natural Earth è disponibile?" — ha due risposte diverse a seconda del percorso
di ingresso, e solo una è osservabile.

## Intervento consigliato

Propagare l'errore: `NewWithOptions` deve fallire (o loggare un WARN con la
variabile mancante) quando `GeoRegistry` non è iniettato e `DefaultRegistry`
fallisce; stesso trattamento in `legacyCompileOptions`. Se si vuole mantenere il
fallback, cacheare anche l'esito negativo per un breve TTL e fare il parse fuori
dal lock (double-checked con un `singleflight`), così N chiamate concorrenti
pagano un parse solo.

## Criteri di accettazione

- [x] Nessun chiamante usa `_` come secondo valore di `DefaultRegistry` su un
      percorso di produzione.
- [x] Un catalogo mancante produce un errore che nomina
      `CHRONONTEMPLATE_CATALOG`.
- [x] Il parse non avviene con `defaultRegistryMu` tenuto.

## Risoluzione

`defaultRegistry` è un `atomic.Pointer[Registry]` e `defaultRegistryLoadMu`
serializza **solo** il caricamento, con double-check sotto il lock: dopo il
primo successo i lettori non prendono alcun lock e un parse lento non blocca chi
ha già un registry. Il fallimento continua a non essere cacheato, quindi il
retry dopo il mount funziona come prima (e il test esistente lo pinna).

Entrambi i chiamanti di produzione propagano ora l'errore: il processor lo
registra con un `log.Printf` che spiega la conseguenza (i map item falliranno
finché il catalogo non è leggibile) e `legacyCompileOptions` fa lo stesso; non
resta nessun `registry, _ := DefaultRegistry()`.

## Rischio di regressione

**Basso/Medio.** Il test `TestDefaultRegistryLoadsFromTheConfiguredCatalog`
pinna già il comportamento di retry dopo il mount; il cambio di cache negativa
deve rispettarlo.
