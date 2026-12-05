# P3-7 — Binari untracked/ignorati

- **Priorità:** P3
- **Stato:** risolto
- **Owner canonico:** igiene repository

## Evidenze

queue/artifact-keys (14 MB); renderinggen/overlay.test (13 MB); renderinggen/processor.test (36 MB)

## Fatto duplicato / rischio

Artefatti di build non tracciati occupano il repo e possono essere committati.

## Criteri di accettazione

- [x] Il binario queue è in `queue/bin/` o ignorato.
- [x] I `.test` locali sono rimossi.
- [x] `git status` non mostra binari.

## Risoluzione

Rimossi `queue/artifact-keys` (14 MB), `renderinggen/overlay.test` e `renderinggen/processor.test`; aggiunto `queue/artifact-keys` a `.gitignore`. `git status` non mostra più binari.
