# RG-AUD-06 — `(*Document).Admit` 49/95

- **Stato:** OPEN
- **Priorità:** P3
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punti 10 e 16 (ratchet differito)
- **Dipendenze:** nessuna; RG-AUD-11 usa il risultato

## Evidenza

| CC | Cognitiva | Funzione | File |
|---:|---:|---|---|
| 49 | **95** | `(*Document).Admit` | `renderinggen/internal/overlay/editoriallayers/document.go:220` |

La complessità cognitiva 95 è la più alta del repository; il valore più vicino
nella stessa tabella è 73 (`validateSchemaKeywords`, `runPrepPool`). Il package
`editoriallayers` è già l'estrazione di riferimento citata dal punto 11 come
precedente pulito (`Document`, geometria dei map callout).

## Perché è un problema

`Admit` è il punto di ammissione: decide cosa entra nel piano editoriale e con
quale priorità. Una funzione con 95 punti di complessità cognitiva è difficile da
verificare per esaustività e rende costoso aggiungere una nuova regola di
ammissione senza romperne una esistente. È anche il candidato che il punto 16
dell'audit nomina esplicitamente per il ratchet.

## Criteri di accettazione

- [ ] Test caratterizzanti **prima** della modifica: tabella di ammissioni
      accettate e rifiutate (per ogni motivo di rifiuto), ordinamento/priorità,
      limiti e casi al confine, con messaggi di errore asseriti.
- [ ] `Admit` decomposta in fasi nominate (normalizzazione, gate di identità,
      gate di timing/geometria, ordinamento, applicazione dei limiti), con
      helper privati nello stesso package; nessun package nuovo e nessun cambio
      di API esportata.
- [ ] Obiettivo: sotto **CC 20** o valore intermedio dichiarato e misurato;
      comportamento osservabile invariato: stesse ammissioni, stessi rifiuti,
      stesso ordine, stessi messaggi.
- [ ] `go test ./internal/overlay/...` verde; se esistono test di
      `editoriallayers` dedicati, restano verdi senza modifiche alle
      asserzioni.
- [ ] `make quality-report` prima/dopo allegato; nessun'altra funzione
      peggiora.
- [ ] `MEASUREMENTS.md` §5 aggiornato.

## Verifica

```sh
cd renderinggen
go test -count=1 ./internal/overlay/...
cd .. && make quality-report
```

## Nota

Se durante la caratterizzazione emergono rami non raggiungibili o non
specificati, non vanno «semplificati» d'ufficio: il ticket li registra e, se
sono morti, diventano un ticket separato di dead code con evidenza.
