# P2-14 — La riga "Picker live" del README è una seconda SSOT dei conteggi e ha già derivato

- **Priorità:** P2
- **Stato:** risolto
- **Owner canonico:** `cmd/motion-catalog` (vista compilata) + i test di wiring

## Evidenze

README.md:82 (`Numeri, metriche e date`: 30 metric, 31 date)
README.md:490-492 (`metric_v1` 20, `date_v1` 20, `entity_card_v1` 10)
renderinggen/internal/overlay/presentation_motion_wiring_test.go:96-98
(total pinnato a 90, con le sette famiglie elencate)
renderinggen/internal/motion/catalog/chronontemplate_catalog.v1.json
(conteggio per `category`: `date_v1` 21, `metric_v1` 20, `entity_card_v1` 10,
`metric_didone_v1` 10, `date_didone_v1` 10, `metric_typewriter_v1` 10,
`date_typewriter_v1` 10)

## Fatto duplicato / rischio

Lo stesso fatto — quante motion presentation esistono e in quali famiglie — è
scritto in tre posti con tre valori:

| Posto | Metric | Date | Totale |
|---|---|---|---|
| README:82 (picker) | 30 | 31 | — |
| README:490-492 | 20 (`metric_v1`) | 20 (`date_v1`) | — |
| Test di wiring | 40 (20+10+10) | 40 (20+10+10) | 90 |
| Catalogo embedded | 20+10+10 | 21+10+10 | 91 righe |

La riga 82 omette entrambe le famiglie `*_typewriter_v1` (aggiunte dopo la
stesura della tabella) e quindi sottostima di 10 metric e 10 date. La riga 491
confronta il numero di **preset picker** di `date_v1` (20) con le **righe di
catalogo** (21): due definizioni diverse dello stesso numero, nello stesso file,
senza dirlo.

Lo stesso README afferma, poche righe sopra la tabella, che i conteggi non vanno
ripetuti in prosa perché "un numero scritto in prosa diventa una seconda fonte di
verità che contraddice il codice". La regola è giusta ed è già violata dal file
che la enuncia.

## Perché è un problema architetturale

Un producer o un editor che usa la tabella per sapere quali famiglie sono
selezionabili conclude che `metric_typewriter_v1`/`date_typewriter_v1` non
esistono, oppure dimensiona una UI su 30/31. Non è un refuso: è change
amplification — aggiungere una famiglia richiede di aggiornare catalogo, test,
registry, README (due punti) e picker, e il gate non copre la prosa.

## Intervento consigliato

Sostituire i numeri della tabella con la famiglia/il comando, non col conteggio
(es. "famiglie: `metric_v1`, `metric_didone_v1`, `metric_typewriter_v1`;
conteggio corrente: `go run ./cmd/motion-catalog`"). Se si vuole un numero
verificato, farlo emettere al catalogo e citare il test che lo pinna, senza
riscriverlo a mano. Correggere `date_v1` 20 vs 21 chiarendo "preset picker" vs
"righe catalogo".

## Criteri di accettazione

- [x] Il README non contiene conteggi di famiglie che possano derivare dal
      catalogo.
- [x] Le famiglie elencate coincidono con quelle del test di wiring.
- [x] `date_v1` non ha due valori senza etichetta diversa.

## Risoluzione

La riga della tabella editoriale elenca ora le sette famiglie (`metric_v1`,
`metric_didone_v1`, `metric_typewriter_v1`, `date_v1`, `date_didone_v1`,
`date_typewriter_v1`, `entity_card_v1`) e rimanda a
`go run ./cmd/motion-catalog` / `motion.Registry.PresentationMotionIDs` invece di
riscrivere i numeri. Lo stesso vale per il paragrafo sul catalogo presentation:
sono spariti `(20 presets)`, `(20)` e `(10)`, e con essi l'ambiguità tra "preset
picker" e "righe di catalogo" che faceva valere 20 e 21 per `date_v1`.

## Rischio di regressione

**Basso.** Solo documentazione; nessun comportamento.
