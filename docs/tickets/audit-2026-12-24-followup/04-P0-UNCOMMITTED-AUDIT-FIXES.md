# [P0] Fix dell'audit precedente non committati e file nuovi untracked

Stato: DONE
Priorità: P0
Categoria: Processo / rilascio / continuità

## Evidenza fattuale

Il working tree del repository `RenderingGen` (root) contiene i fix del primo
audit (`docs/tickets/audit-2026-12-24/`) **solo in locale**: 15 file modificati
e 10 file nuovi non tracciati (`git status --short`):

Modificati:
```
 M queue/internal/migrate/migrate_test.go
 M queue/internal/server/server_test.go
 M queue/internal/server/transition_routes.go
 M renderinggen/cmd/renderinggen/lease.go
 M renderinggen/internal/architecture/duplicate_helpers_test.go
 M renderinggen/internal/overlay/chain_compile.go
 M renderinggen/internal/overlay/entity_card_layout.go
 M renderinggen/internal/overlay/semantic_image_compile.go
 M renderinggen/internal/overlay/subtitle_frame_gate.go
 M renderinggen/internal/overlay/text_metrics.go
 M renderinggen/internal/processor/finalization.go
 M renderinggen/internal/processor/finalization_test.go
 M renderinggen/internal/processor/prepare_stages.go
 M renderinggen/internal/processor/prescale_images.go
 M renderinggen/quality-baseline.txt
```

Untracked (necessari per compilare/testare):
```
renderinggen/internal/leaserenew/{leaserenew.go,leaserenew_test.go}
renderinggen/internal/overlay/{default_motions.go,default_motions_test.go,text_metrics_cache_test.go}
renderinggen/internal/processor/{bounded_parallel.go,bounded_parallel_test.go}
renderinggen/internal/architecture/{file_size_gate_test.go,testdata/file-size-baseline.txt}
queue/internal/server/transition_routes_test.go
docs/tickets/audit-2026-12-24/**
```

Rischio concreto: `renderinggen/cmd/renderinggen/lease.go` e
`renderinggen/internal/processor/finalization.go` importano
`renderinggen/internal/leaserenew`, che è untracked. Un checkout pulito di
`HEAD` **non compila** con questi file modificati ma non committati; il
`go build ./...` eseguito in questo audit è verde solo perché i file untracked
esistono nel working tree. Un `git stash -u` o un clone del repo perde i fix.

## Soluzione

### 1. Verificare e committare in un unico commit tematico

```bash
cd "$REPO_ROOT"   # root del repository RenderingGen
gofmt -w renderinggen queue
cd renderinggen && go build ./... && go vet ./... && cd ../queue && go build ./... && go vet ./... && cd ..
git add -A queue/internal renderinggen docs/tickets/audit-2026-12-24 docs/tickets/audit-2026-12-24-followup
git status --short   # deve mostrare solo staging, nessun untracked residuo
git commit -m "fix(audit-2026-12-24): complexity, leases, fanout, size gate and SSOT fixes"
```

Prima del commit eseguire la suite che il primo audit dichiara verde:

```bash
cd renderinggen
go test ./... -run . -count=1
RENDERINGGEN_SKIP_GPU_E2E=1 go test ./... -count=1
python3 ../scripts/complexity_gate.py
cd ../queue && go test ./... -count=1
cd ../objectstore && go test ./... -count=1
```

### 2. Aggiornare lo stato dei ticket del primo audit

In `docs/tickets/audit-2026-12-24/*.md` i campi `Stato: DONE` vanno portati a
`Stato: DONE` e `01-INDEX.md` marcato come chiuso, solo dopo il commit e la
suite verde. Il commit deve includere i ticket, così che il repository
ricostruisca da solo la storia delle decisioni.

### 3. Gate anti-untracked-in-CI

`renderinggen/internal/architecture` non può vedere i file untracked (sono
visibili dal filesystem, non da git). Aggiungere nel job CI
(`.github/workflows/build.yaml`) prima di build/test:

```yaml
- name: No untracked production Go files
  run: |
    if git ls-files --others --exclude-standard -- '*.go' | grep -v '_test.go$'; then
      echo "untracked production Go files: commit or remove them"
      exit 1
    fi
```

## Verifica

- `git status --short` pulito (nessun file modificato/untracked dopo il commit).
- `git show --stat HEAD` elenca i file sopra.
- Su un clone pulito `git checkout HEAD && cd renderinggen && go build ./...`
  passa.
