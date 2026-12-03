# RG-AUD-10 — Export dei riferimenti schedulato, fresco e osservabile

- **Stato:** OPEN
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punto 2 (limite dichiarato: «the reference
  export is a periodic projection»)

## Evidenza

La retention è reference-gated e il fail-closed è già implementato:

- `SweepOptions.Referenced` vuoto + `MaxAge`/`MaxBytes` → `ErrEmptyReferenceSet`
  (`objectstore/internal/store/retention.go:148`);
- `CollectGarbage` rifiuta allo stesso modo un set vuoto
  (`objectstore/internal/store/gc.go:82`), e `-gc` senza `-referenced` è un
  `log.Fatal`;
- `OBJECTSTORE_REFERENCED` è obbligatorio e il file viene ricaricato a ogni
  pass (`objectstore/cmd/objectstore/main.go:144-166`).

Ma il produttore dell'export **non è schedulato da nessuna parte nel
repository**: `queue/cmd/artifact-keys` è un comando manuale. Non esiste un
timer, un cron, uno script di deploy o un job che lo esegua, e nessuno misura
l'età del file. La documentazione (`docs/operations/artifact-lifecycle.md`)
prescrive «refresh at least once per protection window» senza un meccanismo che
lo garantisca.

I riferimenti di path erano anche sbagliati in due punti, corretti con questo
registro: l'env example indicava `renderinggen/cmd/artifact-keys` e il runbook
non dichiarava la cwd `queue`.

## Perché è un problema

Un export **vecchio ma non vuoto** è il caso pericoloso: il set non è vuoto,
quindi nessun fail-closed scatta, ma gli indirizzi scritti nel ledger dopo
l'export non sono protetti. Con `objectstore -gc -referenced … -gc-delete`, o
con uno sweep `MaxAge`, quegli oggetti risultano orfani e vengono cancellati
anche se un job li possiede. Il fail-closed copre il file mancante o vuoto, non
la sua obsolescenza. È l'unico aperto della campagna con un percorso credibile
di perdita dati.

## Criteri di accettazione

- [ ] Produttore schedulato versionato nel repository (unit `systemd` timer +
      service, oppure cron documentato) che esegue `artifact-keys` a un
      intervallo **inferiore alla finestra di protezione** e con **scrittura
      atomica** (file temporaneo + `rename`), conservando l'export precedente.
- [ ] Freschezza osservabile: età dell'export (`referenced_export_age_seconds`
      o log strutturato) a ogni pass e all'avvio; il valore è nel log anche
      quando il pass è saltato.
- [ ] Età massima configurabile (es. `OBJECTSTORE_REFERENCED_MAX_AGE`, default
      pari alla finestra di protezione). Oltre la soglia il pass **rifiuta**
      invece di proseguire: un export stantio non è un set di riferimenti.
- [ ] La stessa soglia vale per il GC one-shot (`-referenced-max-age`), o il
      ticket documenta perché il GC manuale ne resta fuori.
- [ ] Test: sweep e GC rifiutano un export più vecchio della soglia; il
      comportamento attuale su file mancante/corrotto/vuoto resta coperto.
- [ ] Runbook aggiornato: cosa fare per export mancante, vuoto, corrotto,
      stantio, e come verificare l'età prima di un `-gc-delete`.

## Non obiettivi

- Nessun join transazionale con PostgreSQL a ogni sweep: il contratto resta
  «proiezione periodica», ma con freschezza verificata.
- Nessuna cancellazione automatica dei riferimenti non più presenti: la
  riduzione del set è responsabilità dell'export, che è read-only.

## Verifica

```sh
cd objectstore && go test -count=1 ./internal/store/...
cd queue && go test -count=1 ./cmd/artifact-keys
make verify
```

## Nota di rischio

Finché il ticket è aperto, l'operatore deve verificare a mano l'età di
`OBJECTSTORE_REFERENCED` prima di qualunque pass con `-gc-delete` o con
`MaxAge`. Va scritto nel runbook anche se il ticket non è chiuso.
