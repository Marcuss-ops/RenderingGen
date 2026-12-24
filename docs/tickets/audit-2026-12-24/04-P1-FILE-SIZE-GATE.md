# [P1] Gate dimensione file copre solo overlay (24 file >500 righe fuori)

Stato: DONE
Priorità: P1
SHA auditato: `eb6fc07`

## Evidenza e impatto

L'unico limite dimensionale è `TestOverlayRootFilesStayUnder800`
(`renderinggen/internal/architecture/package_boundaries_test.go:12`), che
scansiona **solo** `renderinggen/internal/overlay/*.go` con soglia 800.

Fuori da `overlay/` ci sono **24 file di produzione oltre 500 righe** senza
alcun ratchet:

```
947  queue/internal/repository/memory/repository.go
787  queue/client/client.go
754  queue/internal/repository/postgres/repository.go
723  renderinggen/internal/workspace/workspace.go
723  renderinggen/internal/motion/types.go
655  renderinggen/internal/architecture/conformance.go
638  renderinggen/internal/geofeatures/geofeatures.go
628  renderinggen/internal/chronon/telemetry.go
611  renderinggen/cmd/renderinggen/bootstrap.go
603  renderinggen/internal/schemaval/schemaval.go
602  queue/scripts/claimbench/main.go
582  renderinggen/internal/processor/prepare_stages.go
581  renderinggen/internal/processor/finalization.go
574  renderinggen/internal/media/profile.go
567  renderinggen/internal/storage/storage.go
566  queue/client/worker.go
543  renderinggen/internal/processor/segments.go
540  renderinggen/cmd/renderinggen/worker_pools.go
526  renderinggen/internal/drive/drive.go
523  renderinggen/internal/chronon/client.go
520  renderinggen/internal/processor/processor.go
520  renderinggen/internal/media/probe.go
505  renderinggen/internal/processor/cumulative_snapshot.go
504  renderinggen/internal/chronon/daemon_lanes.go
```

Il repository ha già il concetto di ratchet (complexity gate). Qui manca: un
file nuovo può nascere a 900 righe senza che nessun test lo rilevi; i 24 file
sopra possono solo crescere.

## Procedura

### 1. Aggiungere il gate con baseline ratchet

Nuovo file: `renderinggen/internal/architecture/file_size_gate_test.go`.

```go
package architecture

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	fileSizeReviewLimit = 500
	fileSizeBaselineRel = "renderinggen/internal/architecture/testdata/file-size-baseline.txt"
)

// TestProductionFileSizeRatchet keeps production files outside the overlay
// root under the 500-line review threshold. Files already over the threshold
// live in a ratchet baseline: they may only shrink. A new offender fails, and
// a baselined file that grew fails too. Refresh with the env below only after
// a deliberate reduction.
func TestProductionFileSizeRatchet(t *testing.T) {
	root := RepoRoot()
	current := map[string]int{}
	for _, mod := range []string{"renderinggen", "queue", "objectstore"} {
		walk := filepath.Join(root, mod)
		err := filepath.WalkDir(walk, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			// overlay root has its own 800-line gate.
			if strings.HasPrefix(rel, "renderinggen/internal/overlay/") {
				return nil
			}
			lines := strings.Count(readText(t, path), "\n")
			if lines > fileSizeReviewLimit {
				current[rel] = lines
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	baselinePath := filepath.Join(root, fileSizeBaselineRel)
	if os.Getenv("RENDERINGGEN_UPDATE_FILE_SIZE_BASELINE") == "1" {
		writeFileSizeBaseline(t, baselinePath, current)
		return
	}
	baseline := readFileSizeBaseline(t, baselinePath)

	for file, lines := range current {
		allowed, ok := baseline[file]
		if !ok {
			t.Errorf("NEW file %s has %d lines (> %d); split it or add a deliberate baseline entry", file, lines, fileSizeReviewLimit)
			continue
		}
		if lines > allowed {
			t.Errorf("GROWN file %s: %d lines (baseline %d)", file, lines, allowed)
		}
	}
	for file, allowed := range baseline {
		lines, ok := current[file]
		if !ok || lines <= fileSizeReviewLimit {
			t.Errorf("STALE baseline %s (%d): file is now under the limit or gone; refresh the baseline", file, allowed)
		}
	}
}

func readFileSizeBaseline(t *testing.T, path string) map[string]int {
	t.Helper()
	out := map[string]int{}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open file-size baseline: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			t.Fatalf("malformed file-size baseline row: %q", line)
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			t.Fatalf("bad line count in %q: %v", line, err)
		}
		out[filepath.ToSlash(strings.TrimSpace(parts[0]))] = n
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func writeFileSizeBaseline(t *testing.T, path string, current map[string]int) {
	t.Helper()
	files := make([]string, 0, len(current))
	for f := range current {
		files = append(files, f)
	}
	sort.Strings(files)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("# File size ratchet baseline — production .go files > 500 lines\n")
	b.WriteString("# outside renderinggen/internal/overlay (which has its own 800-line gate).\n")
	b.WriteString("# Refresh deliberately with RENDERINGGEN_UPDATE_FILE_SIZE_BASELINE=1 go test ./internal/architecture -run TestProductionFileSizeRatchet\n")
	for _, f := range files {
		fmt.Fprintf(&b, "%s\t%d\n", f, current[f])
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
```

Nota: `readText` è già definito in `duplicate_helpers_test.go` nello stesso
package, quindi non va ridefinito. Verificare con `go vet` che non ci siano
duplicati di helper.

### 2. Generare la baseline iniziale

```bash
cd renderinggen
RENDERINGGEN_UPDATE_FILE_SIZE_BASELINE=1 go test ./internal/architecture -run TestProductionFileSizeRatchet -count=1
cat internal/architecture/testdata/file-size-baseline.txt
git add internal/architecture/testdata/file-size-baseline.txt
go test ./internal/architecture -run TestProductionFileSizeRatchet -count=1
```

La baseline iniziale deve contenere esattamente i 24 file elencati sopra con i
loro conteggi correnti. Un commit successivo che aggiunge righe a un file in
baseline fa fallire il test con `GROWN`.

### 3. Aggiornare la documentazione operativa

In `CONFORMANCE.md` (o `docs/operations/`) aggiungere una riga nella tabella
dei gate: "file-size ratchet: <=500 righe fuori da overlay (baseline 24 file,
solo riduzione)".

### 4. CI

Il test vive in `renderinggen/internal/architecture/`, già eseguito dalla step
CI `go test -count=1 ./internal/architecture/...`. Nessuna modifica a
`.github/workflows/build.yaml`.

## Definition of done

- [ ] `TestProductionFileSizeRatchet` presente e verde con baseline di 24 righe.
- [ ] Un file nuovo >500 righe fallisce il gate.
- [ ] Un file baselined che cresce di 1 riga fallisce il gate.
- [ ] Un file baselined ridotto sotto soglia fallisce richiedendo refresh.
- [ ] `go test ./internal/architecture/ -count=1` verde.

## Rollback

Revert del commit: il nuovo test e la baseline sono file aggiunti; nessun
effetto sul codice di produzione.
