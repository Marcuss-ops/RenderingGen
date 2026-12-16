package architecture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestQueueDependencyUsesLocalModule pins the monorepo dependency boundary.
// Published go.mod files must stay consumable without sibling checkouts, while
// local development resolves the checkout's queue/client and contentaddress
// through the committed go.work workspace.
func TestQueueDependencyUsesLocalModule(t *testing.T) {
	root := RepoRoot()
	work, err := os.ReadFile(filepath.Join(root, "go.work"))
	if err != nil {
		t.Fatalf("read go.work: %v", err)
	}
	for _, want := range []string{"./contentaddress", "./queue", "./renderinggen", "./objectstore"} {
		if !strings.Contains(string(work), want) {
			t.Fatalf("go.work must include %q so the monorepo modules resolve locally", want)
		}
	}
	for _, module := range []string{"contentaddress", "queue", "renderinggen", "objectstore"} {
		raw, err := os.ReadFile(filepath.Join(root, module, "go.mod"))
		if err != nil {
			t.Fatalf("read %s/go.mod: %v", module, err)
		}
		if strings.Contains(string(raw), "\nreplace ") {
			t.Fatalf("%s/go.mod must not contain local replace directives; use go.work for local overrides", module)
		}
	}
	renderinggenMod, err := os.ReadFile(filepath.Join(root, "renderinggen", "go.mod"))
	if err != nil {
		t.Fatalf("read renderinggen/go.mod: %v", err)
	}
	if !strings.Contains(string(renderinggenMod), "github.com/Marcuss-ops/RenderingGen/queue v") {
		t.Fatalf("renderinggen/go.mod must require a pinned published queue version")
	}
}
