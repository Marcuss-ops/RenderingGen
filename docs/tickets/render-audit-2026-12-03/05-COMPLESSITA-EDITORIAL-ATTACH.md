# RG-AUD-05 — `attachEditorialEntityData` 63/65 e `attachEditorialMapCallouts` 61/59

- **Stato:** DONE (2026-12-03)
- **Priorità:** P2
- **Repo:** RenderingGen
- **Origine:** audit 2026-12-03, punti 10 e 16 (ratchet differito)
- **Dipendenze:** nessuna; RG-AUD-11 usa il risultato

## Evidenza

`make quality-report` (gocyclo v0.6.0, gocognit v1.2.0) collocava entrambe le
funzioni in cima alla classifica di produzione:

| CC | Cognitiva | Funzione | File |
|---:|---:|---|---|
| 63 | 65 | `attachEditorialEntityData` | `renderinggen/internal/overlay/semantic_editorial_compositions.go` |
| 61 | 59 | `attachEditorialMapCallouts` | `renderinggen/internal/overlay/semantic_editorial_compositions.go` |

Sono nello stesso file, nella stessa famiglia di lowering e condividono il
contratto di validazione (`validateEditorialEnvelope`) e i vincoli di timing e
identità del parent. Il package `overlay` è anche il primo per churn: 617
tocchi di file su 55 commit in 30 giorni (`MEASUREMENTS.md` §2).

## Risultato

| Funzione | Prima | Dopo |
|----------|------:|-----:|
| `attachEditorialEntityData` | 63/65 | **13/12** |
| `attachEditorialMapCallouts` | 61/59 | **11/10** |

Helper nuovi più complessi: `validateEntityAttachmentMember` 13/4,
`validateMapCalloutMember` 12/2; tutti gli altri sono a 10 o sotto. Entrambe le
funzioni originali restano sopra CC 10, quindi il conteggio globale sale di 2
unità ma le due violazioni cognitive spariscono.

## Progresso

**2026-12-03 — entrambe le funzioni decomposte con test di caratterizzazione
scritti prima del refactor.**

- Test di caratterizzazione:
  - `renderinggen/internal/overlay/semantic_editorial_entity_attachment_test.go`
    (28 casi) + golden
    `renderinggen/internal/overlay/testdata/editorial_entity_attachment_admitted.json`.
  - `renderinggen/internal/overlay/semantic_editorial_map_callout_admission_test.go`
    (30 casi) + golden
    `renderinggen/internal/overlay/testdata/editorial_map_callout_admitted.json`.
  - Il driver tabellare è condiviso (`editorialAdmissionCase` /
    `runEditorialAdmissionCases`), così i due file non duplicano il loop:
    `dupl -t 120` sul package resta ai 2 gruppi preesistenti (test-only).
  - Ogni caso asserisce il **messaggio esatto** e che un rifiuto non lasci stato
    parziale; i casi validi sono pinnati dai golden. Verdi sia contro il codice
    originale sia dopo i refactor.
- Decomposizione senza cambiare messaggi, ordine dei gate o piano emesso:
  - entity: `validateEntityAttachmentMember`, `validateEntityAttachmentParent`,
    `parentEntityIdentity`, `parentDeclaresAsset`, `semanticItemByID`,
    `admitEditorialAttachments`, `editorialAttachmentID`,
    `validateEditorialAttachment`, `validateEditorialAttachmentRole`,
    `editorialAttachmentPositionSupported`, `editorialAttachmentWindowUS`;
  - map: `validateMapCalloutMember`, `semanticMapItem`, `admitMapCallouts`,
    `admitMapCallout`, `validateMapCalloutPhoto`,
    `mapCalloutPlacementSupported`, `mapCalloutBox`, `mapCalloutWindowUS`,
    `mapDeclaresVerifiedImage`.
- Misura globale (`gocyclo`/`gocognit` pin, test files esclusi): `304→308` sopra
  CC 10 e `225→224` sopra cognitiva 15. Due delle quattro nuove voci CC non
  vengono da questo ticket: lo stesso working tree contiene lavoro concorrente
  su chain (`attachmentParentItem` 15, `chooseAttachmentPosition`). Contributo
  misurato di questo ticket: +2 voci CC (gli helper nuovi) e −2 cognitive.
- `go test -count=1 ./internal/overlay/` verde.
- Canary GPU:
  - `TestEditorialEntityAttachmentRenderCanary` **PASS**, 5,27 s.
  - `TestEditorialMapCalloutVulkanCanary` **FAIL** con
    `fixed callout card has only 0 photo pixels at frame 0`; lo stesso test
    fallisce identicamente su un worktree pulito a `e899708`, quindi è un
    difetto preesistente del canary/renderer, **non** introdotto da questo
    refactor. Non è una verifica positiva del lowering dei callout.

## Perché è un problema

Sono le due funzioni che il punto 11 dell'audit indica come prossimo passo
esplicito, e sono il punto in cui un errore di lowering diventa un render
sbagliato, non un crash: ogni ramo è un rifiuto con messaggio distinto. La
complessità cognitiva 65/59 significava che modificare un ramo richiedeva tenere
a mente l'intera catena. Non è un difetto funzionale, ma era il costo di
modifica più alto misurato nel repository.

## Criteri di accettazione

- [x] **Prima** dei test di regressione caratterizzanti, non dopo: tabella con
      casi per entrambe le funzioni — composizione valida, identità parent
      assente, timing che esce dal parent, asset non corrispondente, motion o
      label divergenti, attachment duplicato, ruolo non supportato, posizione
      non supportata, callout duplicato. Ogni caso asserisce messaggio e piano
      risultante (JSON golden per i casi validi).
- [x] Decomposizione per responsabilità in helper nominati (envelope e vincoli
      di composition, risoluzione e verifica del parent, gate del timing, gate
      degli attachment/callout, registrazione nella mappa), **senza** creare un
      package nuovo: il punto 11 ha stabilito che il confine non è giustificato.
- [x] Obiettivo: entrambe sotto **CC 20** (13 e 11); nessun cambiamento nei
      messaggi di errore, nel loro ordine o nel piano emesso per i golden.
- [x] `go test ./internal/overlay/...` verde, incluso il canary certificato
      `TestEditorialEntityAttachmentRenderCanary` (eseguito, verde). Il canary
      Vulkan dei callout è eseguito ma rosso già al baseline: vedi Progresso.
- [x] `make quality-report` prima/dopo misurato con gli stessi pin: le due
      funzioni scendono; le uniche nuove voci sopra soglia nel working tree
      sono gli helper di questo ticket e il lavoro concorrente su chain.
- [x] `MEASUREMENTS.md` §5 aggiornato con i nuovi valori e la data.

## Non obiettivi

- Nessun cambio di comportamento o di schema del payload.
- Nessuna rinomina di tipi esportati o spostamento di file che cambi gli
  importer.

## Verifica

```sh
cd renderinggen
go test -count=1 ./internal/overlay/...
CHRONON_BIN=/usr/local/bin/chronon3d_cli \
  go test -tags certification -run '^TestEditorialEntityAttachmentRenderCanary$' \
  -count=1 ./internal/overlay
cd .. && make quality-report
```
