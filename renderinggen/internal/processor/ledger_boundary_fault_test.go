package processor

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
)

// countingBackend wraps a storage backend and counts the writes that actually
// reach L3. A publication-only retry must add ZERO writes: the bytes are already
// there under the content address, and a second PUT would be a silent
// re-upload of a rendered artifact after its completion report was lost.
type countingBackend struct {
	inner storage.Backend

	mu     sync.Mutex
	stores int
}

func (b *countingBackend) Fetch(ctx context.Context, key string) ([]byte, error) {
	return b.inner.Fetch(ctx, key)
}

func (b *countingBackend) Store(ctx context.Context, key string, data []byte) error {
	b.mu.Lock()
	b.stores++
	b.mu.Unlock()
	return b.inner.Store(ctx, key, data)
}

// StoreReader is what the publisher actually calls (streaming PUT). It has to
// be forwarded rather than claimed-and-dropped: a wrapper that only implemented
// Store would make the publication path fail with "storage backend does not
// support streaming writes".
func (b *countingBackend) StoreReader(ctx context.Context, key string, r io.Reader, size int64) error {
	b.mu.Lock()
	b.stores++
	b.mu.Unlock()
	if writer, ok := b.inner.(storage.WriterBackend); ok {
		return writer.StoreReader(ctx, key, r, size)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return b.inner.Store(ctx, key, data)
}

func (b *countingBackend) storeCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stores
}

// TestLostCompletionAfterPublishKeepsTheArtifactReusable is the RG-007 boundary
// test: it injects the failure the audit names between the two phases that
// cannot be transactional together — the object store accepted the bytes and
// the ledger row exists, but the QUEUE completion report is lost.
//
// The required behaviour is not "retry the render". It is:
//
//  1. the publication is durable (the bytes are fetchable under the same key
//     the artifact carries, and local_sha == store_sha == db_sha);
//  2. the lost report downgrades to Rendered with that artifact attached, so
//     the next claim is publication-only;
//  3. that retry completes WITHOUT a second render and WITHOUT a second PUT.
//
// Step 3 is the one that costs money if it regresses, so the write count is
// asserted, not inferred.
func TestLostCompletionAfterPublishKeepsTheArtifactReusable(t *testing.T) {
	backend := &countingBackend{inner: storage.NewMemory()}
	store := storage.New(backend, storage.Options{})
	renderer := &fakeRenderer{write: func(path string) error {
		return os.WriteFile(path, []byte("rendered output bytes"), 0o644)
	}}
	proc := NewWithOptions(t.TempDir(), "software", "0.1.0", "http://store:9000", store, renderer, Options{})

	if err := store.Put(context.Background(), videoHash, []byte("video-bytes")); err != nil {
		t.Fatalf("put asset: %v", err)
	}

	artifact, err := proc.Render(context.Background(), validJob())
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !hasDurableArtifact(&artifact) {
		t.Fatalf("rendered artifact has no storage key: %+v", artifact)
	}
	if artifact.ArtifactHash != artifact.StorageKey {
		t.Fatalf("artifact hash %q != storage key %q: the ledger and the store disagree about the address", artifact.ArtifactHash, artifact.StorageKey)
	}
	if renderer.calls != 1 {
		t.Fatalf("renderer calls = %d, want 1", renderer.calls)
	}
	writesAfterRender := backend.storeCount()
	if writesAfterRender == 0 {
		t.Fatal("render published nothing to L3")
	}

	// Phase 2 fails: the queue never accepted the completion.
	lost := &fakeReportQueue{completeErr: errors.New("queue: 409 lease expired")}
	ReportComplete(context.Background(), lost, validJob().ID, 0, artifact, true)

	if len(lost.completed) != 0 {
		t.Fatalf("a failed completion must not be recorded as completed: %+v", lost.completed)
	}
	if len(lost.permanent) != 0 || len(lost.failed) != 0 {
		t.Fatalf("a durable artifact must not be failed permanently or retryably: permanent=%v failed=%v", lost.permanent, lost.failed)
	}
	if len(lost.rendered) != 1 {
		t.Fatalf("want exactly one Rendered fallback, got %d", len(lost.rendered))
	}
	if lost.rendered[0].StorageKey != artifact.StorageKey {
		t.Fatalf("Rendered carried %q, want the published key %q", lost.rendered[0].StorageKey, artifact.StorageKey)
	}

	// The bytes survive the lost report: the object is durable, so the job is
	// a publication retry, not an orphan to be garbage collected.
	published, err := store.Get(context.Background(), artifact.StorageKey)
	if err != nil {
		t.Fatalf("published object is not fetchable after the lost report: %v", err)
	}
	if len(published) == 0 {
		t.Fatal("published object is empty")
	}

	// Phase 2 retry: the same artifact completes.
	retry := &fakeReportQueue{}
	ReportComplete(context.Background(), retry, validJob().ID, 0, artifact, true)
	if len(retry.completed) != 1 {
		t.Fatalf("publication retry did not complete: %+v", retry.completed)
	}
	if retry.completed[0].StorageKey != artifact.StorageKey {
		t.Fatalf("completed %q, want %q", retry.completed[0].StorageKey, artifact.StorageKey)
	}

	if renderer.calls != 1 {
		t.Fatalf("the lost report triggered a re-render: renderer calls = %d, want 1", renderer.calls)
	}
	if got := backend.storeCount(); got != writesAfterRender {
		t.Fatalf("publication-only retry wrote to the object store again: writes %d -> %d", writesAfterRender, got)
	}
}
