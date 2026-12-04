# RG-AUD-06 — `(*Document).Admit` 49/95

- **Stato:** DONE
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

- [x] Test caratterizzanti **prima** della modifica: tabella di ammissioni
      accettate e rifiutate (per ogni motivo di rifiuto), ordinamento/priorità,
      limiti e casi al confine, con messaggi di errore asseriti.
      → `admit_characterization_test.go`: 29 rifiuti con codice, layer e
      dettaglio esatti, più il piano accettato (RoleCounts, Callouts,
      Attachments).
- [x] `Admit` decomposta in fasi nominate (normalizzazione, gate di identità,
      gate di timing/geometria, ordinamento, applicazione dei limiti), con
      helper privati nello stesso package; nessun package nuovo e nessun cambio
      di API esportata.
      → `admitHeader`, `admitLayer`, `admitRole` e un gate per famiglia
      (`admitBackground`, `admitPayloadLayer`, `admitMapCallout`,
      `admitChapter`, `admitAttachment`).
- [x] Obiettivo: sotto **CC 20** o valore intermedio dichiarato e misurato;
      comportamento osservabile invariato: stesse ammissioni, stessi rifiuti,
      stesso ordine, stessi messaggi.
      → `(*Document).Admit` **49/95 → 6/6**; helper più complesso
      `(*admission).admitLayer` 12/11 (sotto 20).
- [x] `go test ./internal/overlay/...` verde; se esistono test di
      `editoriallayers` dedicati, restano verdi senza modifiche alle
      asserzioni.
      → verde; i test `editoriallayers` esistenti non sono stati modificati.
- [x] `make quality-report` prima/dopo allegato; nessun'altra funzione
      peggiora.
      → §5 di `MEASUREMENTS.md`; nessun helper sopra 20, nessuna nuova
      violazione cognitiva.
- [x] `MEASUREMENTS.md` §5 aggiornato.
      → conteggi 313/222 e tabella before/after con le funzioni estratte.

## Esito (2026-12-03)

La caratterizzazione è stata scritta e resa verde PRIMA della decomposizione,
quindi ogni fase estratta conserva la posizione e il messaggio del gate
originale. L'ordine osservabile — header, envelope del layer, gate di ruolo,
conteggio — è lo stesso: `RoleCounts` viene incrementato solo dopo che il gate
di ruolo accetta.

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
