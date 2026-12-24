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
