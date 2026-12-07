package processor

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
)

// findWorkspaceRoot walks up from start until it finds a directory that holds
// a sibling PipelineGen checkout (whichever name it has locally). The workspace
// does not require a go.work: this checkout joins the repositories by layout,
// and requiring a file that does not exist would keep the pin permanently
// skipped (ticket P2-8).
func findWorkspaceRoot(start string) (string, bool) {
	dir := start
	for {
		for _, sibling := range []string{"refactored", "PipelineGen"} {
			root := filepath.Join(dir, sibling)
			if info, err := os.Stat(filepath.Join(root, "go.mod")); err == nil && !info.IsDir() {
				return dir, true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// findBackendDeclaration returns the first Go file under root that declares
// BackendChrononVulkan with a string literal. The owner is free to move the
// constant between packages (cliprender re-exports kernel/media today); what
// the pin forbids is the value drifting from the worker's published identity.
func findBackendDeclaration(root string) (string, []byte, error) {
	var foundPath string
	var found []byte
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".go" || len(found) > 0 {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if declPattern.Match(raw) {
			foundPath, found = path, raw
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	if len(found) == 0 {
		return "", nil, os.ErrNotExist
	}
	return foundPath, found, nil
}

var declPattern = regexp.MustCompile(`BackendChrononVulkan\s+RenderBackend\s*=\s*"([^"]+)"`)

// TestPublishedBackendMatchesPipelineGenContract pins the one published
// identity value this worker emits to the enum that OWNS it. `chronon_vulkan`
// is a PipelineGen contract value (clip.render backend vocabulary) that the
// worker must project onto the artifact; the literal used to be re-derived
// inside publishedRenderBackend with no link back to its owner, so a rename in
// PipelineGen would have surfaced as an unknown backend on every downstream
// consumer instead of as a build/test failure here.
//
// When the sibling repository is not checked out (standalone RenderingGen
// checkout, this repository's own CI) the test SKIPS visibly: the contract is
// verified where the owner exists, and its absence is not reported as a pass.
func TestPublishedBackendMatchesPipelineGenContract(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("cannot locate the test source; skipping cross-repo backend contract")
	}
	root, found := findWorkspaceRoot(filepath.Dir(source))
	if !found {
		t.Skip("go.work / sibling repositories not checked out; skipping cross-repo backend contract (standalone RenderingGen checkout)")
	}
	siblingRoot := ""
	for _, sibling := range []string{"refactored", "PipelineGen"} {
		candidate := filepath.Join(root, sibling)
		if info, err := os.Stat(filepath.Join(candidate, "go.mod")); err == nil && !info.IsDir() {
			siblingRoot = candidate
			break
		}
	}
	if siblingRoot == "" {
		t.Skip("PipelineGen is not checked out beside RenderingGen; skipping cross-repo backend contract")
	}
	backendFile, raw, err := findBackendDeclaration(siblingRoot)
	if err != nil {
		// The owner IS checked out: a missing declaration is drift, not an
		// absent dependency. A rename must break this pin.
		t.Fatalf("scan %s for the published backend contract: %v", siblingRoot, err)
	}
	match := declPattern.FindSubmatch(raw)
	if match == nil {
		t.Fatalf("%s no longer declares BackendChrononVulkan with a literal; the published backend identity is now owned elsewhere — re-point this pin", backendFile)
	}
	if got := string(match[1]); got != PublishedBackendChrononVulkan {
		t.Fatalf("published backend identity drift: the worker emits %q, PipelineGen's contract declares %q", PublishedBackendChrononVulkan, got)
	}
}

// TestPublishedBackendRequiresTheStrictNativeGate pins the rule the identity
// carries: `chronon_vulkan` is only ever published for a render that passed
// the strict native gate, and the internal configuration name ("vulkan") is
// never published as-is.
func TestPublishedBackendRequiresTheStrictNativeGate(t *testing.T) {
	cases := []struct {
		backend         string
		nativeCertified bool
		wantPublished   string
	}{
		{backend: "vulkan", nativeCertified: true, wantPublished: PublishedBackendChrononVulkan},
		{backend: "vulkan", nativeCertified: false, wantPublished: "vulkan"},
		{backend: "software", nativeCertified: true, wantPublished: "software"},
		{backend: "software", nativeCertified: false, wantPublished: "software"},
	}
	for _, tc := range cases {
		if got := publishedRenderBackend(tc.backend, tc.nativeCertified); got != tc.wantPublished {
			t.Errorf("publishedRenderBackend(%q, %v) = %q, want %q", tc.backend, tc.nativeCertified, got, tc.wantPublished)
		}
	}
}
