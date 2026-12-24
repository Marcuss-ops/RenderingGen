package architecture

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoDuplicateFileHashPrimitive keeps hashio.File as the worker's only
// file-hashing entry point. The removed hashFileContent was byte-for-byte the
// same function; a new local copy must fail this gate instead of drifting.
func TestNoDuplicateFileHashPrimitive(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if strings.Contains(text, "func hashFile(") || strings.Contains(text, "func hashFileContent(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("worker file hashing must go through hashio.File; local primitive found in %v", offenders)
	}
	l2 := filepath.Join(RepoRoot(), "renderinggen", "internal", "storage", "l2.go")
	if !strings.Contains(readText(t, l2), "hashio.File(p)") {
		t.Fatal("storage/l2.go must verify cache bytes through hashio.File")
	}
}

// TestCLIResolversStayShared prevents the four demo commands from growing their
// own copies of the Chronon and assets-root lookup again.
func TestCLIResolversStayShared(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen", "cmd"), func(path, text string) {
		if strings.Contains(text, "func resolveChronon(") || strings.Contains(text, "func resolveAssetsRoot(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("commands must use internal/cli resolvers; local copies found in %v", offenders)
	}
}

// TestFiniteUsesOneImplementation pins the numeric predicate to
// numeric.Finite. Local wrappers are allowed for call-site readability, but a
// second math.IsNaN/math.IsInf implementation is not.
func TestFiniteUsesOneImplementation(t *testing.T) {
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		for i, line := range strings.Split(text, "\n") {
			if !strings.Contains(line, "func finite(value float64) bool") && !strings.Contains(line, "func finiteFloat(value float64) bool") {
				continue
			}
			if !strings.Contains(line, "numeric.Finite") {
				t.Errorf("%s:%d defines a second finite predicate: %s", path, i+1, strings.TrimSpace(line))
			}
		}
	})
}

// TestTransitionHandlersShareTheWorkerLeaseGuard keeps the worker+lease guard in
// one helper: the failPermanently handler once reimplemented it by hand and
// silently returned 200 on a malformed body.
func TestTransitionHandlersShareTheWorkerLeaseGuard(t *testing.T) {
	text := readText(t, filepath.Join(RepoRoot(), "queue", "internal", "server", "transition_routes.go"))
	if got := strings.Count(text, "requireWorkerLease(w, req.Worker, req.LeaseGeneration)"); got < 6 {
		t.Fatalf("transition_routes.go must use requireWorkerLease in every transition handler; found %d uses", got)
	}
}

// TestCLISlugifyHasOneOwner keeps slug generation in internal/cli. The two map
// demo commands used to carry their own slightly different copies.
func TestCLISlugifyHasOneOwner(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen", "cmd"), func(path, text string) {
		if strings.Contains(text, "func slugify(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("slug generation must use cli.Slugify; local copy found in %v", offenders)
	}
}

// TestMicrosecondWindowValidationHasOneOwner keeps the overflow-safe span
// predicate in internal/timewindow. A local maxInt64()/uint64(0)>>1 overflow
// guard is how the editorial validators drifted apart before.
func TestMicrosecondWindowValidationHasOneOwner(t *testing.T) {
	owner := filepath.ToSlash(filepath.Join(RepoRoot(), "renderinggen", "internal", "timewindow", "timewindow.go"))
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if path == owner {
			return
		}
		if strings.Contains(text, "uint64(0)>>1") || strings.Contains(text, "uint64(0) >> 1") || strings.Contains(text, "func maxInt64()") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("microsecond overflow guard must live in internal/timewindow only; found in %v", offenders)
	}
}

// TestNoFloat64IntMinHelper rejects int64 min implemented through float64
// conversion (precision loss beyond 2^53) instead of the builtin min.
func TestNoFloat64IntMinHelper(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if strings.Contains(text, "int64(math.Min(float64(") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("integer min must use the builtin min, not float64 conversion: %v", offenders)
	}
}

// TestNoLocalStringMembershipHelper keeps string membership on slices.Contains.
// A local containsString must either not exist or delegate to slices.Contains.
func TestNoLocalStringMembershipHelper(t *testing.T) {
	var offenders []string
	walkProductionGo(t, filepath.Join(RepoRoot(), "renderinggen"), func(path, text string) {
		if !strings.Contains(text, "func containsString(") {
			return
		}
		if !strings.Contains(text, "slices.Contains(values, want)") {
			offenders = append(offenders, path)
		}
	})
	if len(offenders) > 0 {
		t.Fatalf("string membership must use slices.Contains; local helper in %v", offenders)
	}
}

func walkProductionGo(t *testing.T, root string, visit func(path, text string)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		visit(filepath.ToSlash(path), readText(t, path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
