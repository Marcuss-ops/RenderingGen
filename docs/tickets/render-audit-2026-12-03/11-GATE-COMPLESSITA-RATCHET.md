# RG-AUD-11 — Gate di complessità con ratchet sulla baseline

- **Stato:** DONE (2026-12-05)
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 16 (soglia dura deliberatamente non
  aggiunta)
- **Dipendenze:** RG-AUD-05 e RG-AUD-06 per la prima riduzione reale

## Evidenza

`make quality-report` è un **report**, non un gate:

```text
produzione, CC > 10:        304 funzioni
produzione, cognitiva > 15: 225 funzioni
dupl -t 120:                3 gruppi
```

Non esiste alcun controllo che fallisca se una funzione peggiora o se ne
introduce una nuova oltre soglia. La motivazione della scelta è in
`00-AUDIT-RESPONSE.md` §16: una soglia dura sarebbe rossa dal primo giorno e
l'unico modo per farla passare subito sarebbe disabilitarla o baselinare tutti
e 304 i casi, cioè un permesso generale.

## Perché è un problema

Senza ratchet la complessità può solo crescere: i due hotspot (RG-AUD-05/06)
sono in un package con 617 tocchi di file in 30 giorni. Il report manuale non
protegge nulla in CI, e nessuno lo esegue su ogni modifica. Il punto 16
dell'audit chiede un gate anti-regressione: il modo onesto è il ratchet, non la
soglia secca.

## Criteri di accettazione

- [x] File di baseline versionato (es. `renderinggen/quality-baseline.txt`) con
      una riga per violazione: file, funzione, CC, cognitiva, generato da un
      comando pinnato e riproducibile.
- [x] `make complexity-gate` fallisce se:
      1. compare una violazione **non** in baseline;
      2. una funzione in baseline **peggiora** CC o cognitiva;
      3. una funzione in baseline **sparisce o migliora** senza che la baseline
         sia stata aggiornata esplicitamente (per impedire che il file marcisca).
      Un flag `--update` rigenera la baseline e la sua revisione è obbligatoria
      nel diff.
- [x] Il gate accetta solo diminuzioni della baseline: dopo RG-AUD-05/06 la
      baseline si riduce e non può tornare a crescere.
- [x] Meccanismo di eccezione esplicito (allowlist con motivo e data), mai una
      disattivazione globale.
- [x] Wiring in `.github/workflows/build.yaml` (job `test-renderinggen`) accanto
      a vet e deadcode; nessun gate che richieda rete oltre `go run` dei tool
      pinnati.
- [x] Il target è documentato nel README e nei commenti del Makefile.

## Non obiettivi

- Non azzerare le 304/225 violazioni: il ratchet impedisce il peggioramento, non
  impone una riscrittura.
- Non introdurre soglie nuove sui file (> 500 LOC) senza la stessa logica di
  baseline: sarebbe lo stesso problema.

## Verifica

```sh
make complexity-gate          # deve passare sulla baseline corrente
# prova di regressione: alzare artificialmente una funzione, il gate deve fallire
make complexity-gate; echo "exit=$?"   # atteso != 0
make verify
```

## Esito (2026-12-05)

- **Baseline:** `renderinggen/quality-baseline.txt`, 333 funzioni sopra soglia
  (340 righe con intestazione), generata da `scripts/complexity_gate.py` con
  gocyclo **v0.6.0** (`-over 10`) e gocognit **v1.2.0** (`-over 15`), versioni
  pinnate nello script come in `quality-report`.
- **Target:** `make complexity-gate` e `make complexity-baseline`
  (`--update`). La baseline è ordinata e stabile; il diff è la revisione.
- **Prova di regressione eseguita:** baseline alterata di +1 su una funzione →
  `WORSE … FAIL (exit 1)`; alterata di -1 → `IMPROVED … FAIL (exit 1)`;
  baseline reale → `PASS (exit 0)`.
- **Eccezioni:** `renderinggen/quality-exceptions.tsv`
  (`file<TAB>funzione<TAB>cc|cognitive<TAB>max<TAB>motivo<TAB>data`). Il gate
  rifiuta metriche sconosciute, ceiling non numerici, motivi vuoti, date non
  `YYYY-MM-DD` e un'eccezione rimasta su una funzione non più sopra soglia.
- **CI:** step `python3 ../scripts/complexity_gate.py` nel job
  `test-renderinggen`, subito dopo `go vet` e prima di deadcode; richiede solo
  i `go run` pinnati.
- **Documentazione:** sezione “Quality gates” del `README.md` e commenti dei
  due target. Non esiste un target `make help` in questo repository.

## Nota

Il gate va introdotto **dopo** almeno una riduzione (RG-AUD-05): una baseline
generata subito dopo la campagna sarebbe una fotografia dei 304 casi esistenti
e non dimostrerebbe che il meccanismo sa scendere.
