package architecture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestQueueDependencyUsesLocalModule pins the monorepo dependency edge. The
// worker's Dockerfile copies queue/ to /queue and its CI job checks out the
// queue module beside renderinggen, but without this replace Go silently built
// against the published queue@v0.1.0 in the module cache. The local client and
// the worker could then disagree about the wire vocabulary while both tests
// stayed green.
func TestQueueDependencyUsesLocalModule(t *testing.T) {
	path := filepath.Join(RepoRoot(), "renderinggen", "go.mod")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	const want = "replace github.com/Marcuss-ops/RenderingGen/queue => ../queue"
	if !strings.Contains(string(raw), want) {
		t.Fatalf("%s must contain %q: the worker must compile against the checkout's queue/client, not the published module", path, want)
	}
}
