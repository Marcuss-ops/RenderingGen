# RG-AUD-08 — Pubblicare il working tree e verificare la CI

- **Stato:** OPEN
- **Priorità:** P1
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, limiti esterni 1 e 5 della risposta

## Evidenza

Tutti i fix dei punti 1–12 e 16 vivono **solo nel working tree**, sopra la
baseline `e899708`:

```text
 M Makefile
 M docs/operations/artifact-lifecycle.md
 M objectstore/cmd/objectstore/main.go
 M objectstore/internal/store/retention.go
 M objectstore/internal/store/retention_test.go
 M objectstore/objectstore.env.example
 M queue/README.md
 M queue/client/worker.go
 M queue/internal/repository/{memory,postgres}/…
 M queue/internal/service/artifact_validation.go
 M renderinggen/internal/processor/finalization.go
 M renderinggen/internal/processor/parent_artifact.go
 M renderinggen/internal/processor/publish_drive.go
 M renderinggen/internal/drive/…
 …
```

`make verify` è passato **in locale** (gofmt, build standalone, deadcode, vet,
unit + conformance) e `make conformance` è pulito, ma:

- nessun commit e nessun push;
- nessuna run CI da questo checkout: i nuovi gate non sono mai stati eseguiti
  dal workflow;
- il working tree contiene anche modifiche concorrenti non rivendicate da
  questa campagna (retry idempotency della coda, retention dei font pinnati).

## Perché è un problema

La campagna è verificabile solo su questa macchina. Se il checkout si perde, i
13 punti chiusi tornano aperti. Inoltre una parte delle modifiche non è di
questa campagna: un commit unico le attribuirebbe tutte allo stesso autore e
renderebbe la review impossibile. La CI è l'unico posto dove i gate
(`-race`, certification, conformance, deadcode) girano davvero sul commit.

## Criteri di accettazione

- [ ] Le modifiche concorrenti sono separate dalle modifiche della campagna:
      o restano fuori dal commit, o entrano in un commit proprio con
      attribuzione esplicita. La scelta è scritta nel ticket.
- [ ] Commit in fette reviewable e costruibili, non uno unico. Ordine
      suggerito: (1) validazione artefatti e retention, (2) Drive integrity e
      diagnostica, (3) policy di pubblicazione e retry parent, (4) parità
      repository e test, (5) docs, misure e ticket.
- [ ] Ogni fetta passa `make verify` prima del commit; nessun commit con gate
      noto rosso.
- [ ] Push del branch (autorizzazione esplicita richiesta) e run CI verde su
      `build.yaml`: vet nei tre moduli, deadcode, `-race`, suite certification
      overlay, `make conformance`.
- [ ] `make quality-report` eseguito in CI o dichiarato local-only con il
      motivo; nessun gate nuovo aggiunto silenziosamente.
- [ ] SHA del commit pubblicato annotato in `00-AUDIT-RESPONSE.md` e in questo
      ticket, con link alla run.

## Esito gate locali (2026-12-03)

Tutti eseguiti sullo stesso working tree, exit 0:

```text
make verify          → gofmt, module standalone, deadcode (clean, nessuna
                        allowlist usata), go vet e unit test sui tre moduli: OK
make conformance     → conformance: clean (3 targets, 0 baselined)
make quality-report  → OK; restano i 3 gruppi `dupl` di RG-AUD-09 e le
                        complessità già misurate in MEASUREMENTS.md
git diff --check     → nessun whitespace error
```

Il deadcode ora è pulito senza allowlist: l'item del registro è chiuso sul
working tree. Nessun gate locale è rosso; quello che manca è solo la
pubblicazione (commit/push) e la run CI sul commit pubblicato.

## Verifica

```sh
make verify
make conformance
make quality-report
git diff --check
# dopo il push:
gh run list --workflow build.yaml --limit 5
```

## Blocchi

Richiede autorizzazione a creare commit e a pushare. Senza, il ticket resta
aperto e la campagna resta non durevole: è il motivo per cui è P1.
