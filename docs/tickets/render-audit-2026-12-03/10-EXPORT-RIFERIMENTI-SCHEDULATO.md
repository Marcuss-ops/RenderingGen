# RG-AUD-10 — Export dei riferimenti schedulato, fresco e osservabile

- **Stato:** DONE (2026-12-03) — codice e test nel working tree; l'installazione dei
  unit sull'host resta stato di deployment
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

- [x] Produttore schedulato versionato nel repository (unit `systemd` timer +
      service, oppure cron documentato) che esegue `artifact-keys` a un
      intervallo **inferiore alla finestra di protezione** e con **scrittura
      atomica** (file temporaneo + `rename`), conservando l'export precedente.
      → `infra/systemd/renderinggen-artifact-keys.timer` (30m),
      `.service`, `.wrapper.sh`; `writeExportFileAtomic` installa con `rename`
      e conserva `referenced-keys.txt.prev`.
- [x] Freschezza osservabile: età dell'export (`referenced_export_age_seconds`
      o log strutturato) a ogni pass e all'avvio; il valore è nel log anche
      quando il pass è saltato. → log all'avvio, e
      `referenced_export_age_seconds=` su ogni pass, skip e rifiuto.
- [x] Età massima configurabile (es. `OBJECTSTORE_REFERENCED_MAX_AGE`, default
      pari alla finestra di protezione). Oltre la soglia il pass **rifiuta**
      invece di proseguire: un export stantio non è un set di riferimenti.
      → default `min(OBJECTSTORE_MAX_AGE, OBJECTSTORE_SWEEP_PROTECT_AGE)`,
      override positivo richiesto.
- [x] La stessa soglia vale per il GC one-shot (`-referenced-max-age`), o il
      ticket documenta perché il GC manuale ne resta fuori. → default
      `-min-age`, obbligatoria esplicita con `-min-age 0`.
- [x] Test: sweep e GC rifiutano un export più vecchio della soglia; il
      comportamento attuale su file mancante/corrotto/vuoto resta coperto.
- [x] Runbook aggiornato: cosa fare per export mancante, vuoto, corrotto,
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

## Esito implementazione (2026-12-03)

- **Export atomico:** `queue/cmd/artifact-keys` scrive in un file temporaneo
  nella stessa directory, fa `fsync`, copia l'export corrente in `.prev` e solo
  allora fa `rename`. Un export fallito lascia intatto il set precedente e non
  lascia file temporanei (`writeExportFileAtomic`).
- **Timer versionato:** `infra/systemd/renderinggen-artifact-keys.timer`
  (`OnUnitActiveSec=30m`, `Persistent=true`) + `.service` (`Type=oneshot`) +
  wrapper che riusa lo stesso `RENDERINGGEN_ENV_FILE` della queue
  (`PIPELINEGEN_MEDIA_POSTGRES_DSN` → `DATABASE_URL`).
- **Gate di freschezza:** `store.checkReferenceFreshness` (condiviso da `Sweep`
  e `CollectGarbage`) rifiuta con `ErrStaleReferenceSet` un export più vecchio
  di `MaxReferenceAge`; età sconosciuta = stantia. Lo sweep automatico legge
  `OBJECTSTORE_REFERENCED_MAX_AGE` (default `min(MAX_AGE, PROTECT_AGE)`),
  logga `referenced_export_age_seconds` e non cancella nulla se il file è
  vecchio, mancante o illeggibile. Il GC one-shot usa `-referenced-max-age`
  (default `-min-age`, esplicito obbligatorio con `-min-age 0`) e logga
  `referenced-age=` nella riga `gc scan:`.
- **Verifiche:** `cd objectstore && go build ./... && go test ./internal/store/
  ./cmd/objectstore/ -count=1` e `cd queue && go build ./cmd/artifact-keys &&
  go test ./cmd/artifact-keys/ -count=1` verdi (inclusi i nuovi casi stantio /
  età sconosciuta / export atomico). `systemd-analyze verify` accetta la sintassi
  dei due unit; segnala solo il wrapper non installato in
  `/usr/local/libexec/` (stato di deployment, atteso su questa macchina).
- **Residuo:** installare i tre file in `infra/systemd/` sull'host, abilitare
  `renderinggen-artifact-keys.timer` e verificare che
  `systemctl list-timers` mostri il refresh dentro la finestra.

## Nota di rischio

Finché i unit non sono installati sull'host, l'operatore deve verificare a mano
l'età di `OBJECTSTORE_REFERENCED` prima di qualunque pass con `-gc-delete` o con
`MaxAge`. Sweep e GC rifiutano comunque un export più vecchio della soglia, ma un
refresh fermo degrada la raccolta a "nessuna cancellazione".
