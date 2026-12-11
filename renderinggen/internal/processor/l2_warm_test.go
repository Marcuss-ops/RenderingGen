package processor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/hashio"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
)

// fetchCountingBackend counts L3 reads. A warm L2 must satisfy LocalPath
// without touching the backend; that is the observable difference the L2 warm
// fixes are meant to make.
type fetchCountingBackend struct {
	*storage.Memory
	fetches int
}

func (b *fetchCountingBackend) Fetch(ctx context.Context, key string) ([]byte, error) {
	b.fetches++
	return b.Memory.Fetch(ctx, key)
}

func warmTestStore(t *testing.T) (*storage.Client, *fetchCountingBackend) {
	t.Helper()
	backend := &fetchCountingBackend{Memory: storage.NewMemory()}
	store := storage.New(backend, storage.Options{L2Dir: t.TempDir()})
	return store, backend
}

func warmTestFile(t *testing.T, body []byte) (string, string, os.FileInfo) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "artifact.mp4")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	hash, _, err := hashio.File(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, hash, info
}

func requireWarmL2(t *testing.T, store *storage.Client, backend *fetchCountingBackend, hash string) {
	t.Helper()
	if _, _, err := store.LocalPath(context.Background(), hash); err != nil {
		t.Fatalf("LocalPath after publication: %v", err)
	}
	if backend.fetches != 0 {
		t.Fatalf("LocalPath fetched from L3 %d times, want 0 (L2 cold after publication)", backend.fetches)
	}
}

// TestPublishArtifactBytesNonStagedWarmsL2 pins the non-staged publication
// path: it used to open the file and call PutReader, which wrote L3 only and
// left the parent finalizer to download its own child from L3.
func TestPublishArtifactBytesNonStagedWarmsL2(t *testing.T) {
	store, backend := warmTestStore(t)
	proc := &Processor{store: store}
	path, hash, info := warmTestFile(t, []byte("non-staged artifact bytes"))

	if err := proc.publishArtifactBytes(context.Background(), storeArtifactInput{
		jobID: "non-staged", outputPath: path, phaseMetrics: map[string]float64{},
	}, hash, false, nil, info); err != nil {
		t.Fatalf("publishArtifactBytes: %v", err)
	}
	requireWarmL2(t, store, backend, hash)
}

// TestPublishArtifactBytesTailUploadWarmsL2 pins the staged branch: the stream
// installs L3 while the mux is still appending, so the finished local file is
// the only source that can populate L2 without an L3 round trip.
func TestPublishArtifactBytesTailUploadWarmsL2(t *testing.T) {
	store, backend := warmTestStore(t)
	proc := &Processor{store: store}
	path, hash, info := warmTestFile(t, []byte("tail-uploaded artifact bytes"))
	if err := backend.Memory.Store(context.Background(), hash, []byte("tail-uploaded artifact bytes")); err != nil {
		t.Fatal(err)
	}

	if err := proc.publishArtifactBytes(context.Background(), storeArtifactInput{
		jobID: "tail", outputPath: path, phaseMetrics: map[string]float64{},
	}, hash, true, &stagedUpload{startedAt: time.Now(), endAt: time.Now()}, info); err != nil {
		t.Fatalf("publishArtifactBytes(staged): %v", err)
	}
	requireWarmL2(t, store, backend, hash)
}

// TestPersistParentArtifactFallbackWarmsL2 pins the non-staging fallback: the
// parent file was just hashed by artifactFromFile, so PutFile's second full
// read was pure waste. The upload must warm L2 from that same file.
func TestPersistParentArtifactFallbackWarmsL2(t *testing.T) {
	store, backend := warmTestStore(t)
	path, hash, _ := warmTestFile(t, []byte("parent artifact bytes"))

	artifact, err := persistParentArtifact(context.Background(), store, "parent-job", path)
	if err != nil {
		t.Fatalf("persistParentArtifact: %v", err)
	}
	if artifact.ArtifactHash != hash {
		t.Fatalf("artifact hash = %s, want %s", artifact.ArtifactHash, hash)
	}
	requireWarmL2(t, store, backend, hash)
}
