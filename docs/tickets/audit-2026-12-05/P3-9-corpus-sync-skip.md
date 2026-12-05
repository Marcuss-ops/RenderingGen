# P3-9 — Il test di sync del corpus salta senza sibling

- **Priorità:** P3
- **Stato:** bloccato
- **Owner canonico:** workspace contracts

## Evidenze

contracts/overlay-v2; renderinggen/internal/architecture/contract_corpus_sync_test.go

## Fatto duplicato / rischio

Il corpus upstream e la copia vendored possono divergere nella CI standalone.

## Criteri di accettazione

- [ ] Il sync gira nel workspace CI.
- [ ] Il test ermetico sui digest resta.
- [ ] Lo skip standalone è documentato.

## Risoluzione

**Bloccato.** Il sync richiede il workspace sibling del corpus, assente in questo checkout; senza sibling il test salta. Il test ermetico sui digest resta la prova standalone. Serve una CI multi-repo o un corpus vendored con digest aggiornati.
