package storage

import (
	"bytes"
	"context"
	"sync"
	"testing"
)

// TestGetReturnsSharedL1Backing pins the fan-out half of the ownership
// contract: after the object is resident in L1, two Gets return the same
// immutable backing array instead of one copy per caller.
func TestGetReturnsSharedL1Backing(t *testing.T) {
	ctx := context.Background()
	payload := []byte("immutable shared payload")
	hash := Hash(payload)
	backend := NewMemory()
	if err := backend.Store(ctx, hash, payload); err != nil {
		t.Fatal(err)
	}
	c := New(backend, Options{L1MaxBytes: 1 << 20, L2Dir: t.TempDir()})
	if _, err := c.Get(ctx, hash); err != nil {
		t.Fatalf("warm: %v", err)
	}

	first, err := c.Get(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Get(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if &first[0] != &second[0] {
		t.Fatal("two L1 Gets returned different backing arrays; the fan-out still copies")
	}
	if !bytes.Equal(first, payload) {
		t.Fatalf("shared bytes = %q, want %q", first, payload)
	}

	// The contract's escape hatch: a caller that needs to mutate copies first.
	// Mutating the copy must not change what the cache serves to the next reader.
	owned := append([]byte(nil), second...)
	owned[0] = 'X'
	third, err := c.Get(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(third, payload) {
		t.Fatalf("mutating a caller-owned copy changed the cache: got %q, want %q", third, payload)
	}
}

// TestGetConcurrentReadersShareBytes is the waiter test: many goroutines read
// the same shared slice concurrently. They only read, as the contract requires,
// so -race must stay clean and every reader must see the certified bytes.
func TestGetConcurrentReadersShareBytes(t *testing.T) {
	ctx := context.Background()
	payload := bytes.Repeat([]byte("reader"), 256)
	hash := Hash(payload)
	backend := NewMemory()
	if err := backend.Store(ctx, hash, payload); err != nil {
		t.Fatal(err)
	}
	c := New(backend, Options{L1MaxBytes: 1 << 20, L2Dir: t.TempDir()})
	if _, err := c.Get(ctx, hash); err != nil {
		t.Fatalf("warm: %v", err)
	}

	const readers = 32
	var wg sync.WaitGroup
	errs := make(chan string, readers)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := c.Get(ctx, hash)
			if err != nil {
				errs <- err.Error()
				return
			}
			if !bytes.Equal(data, payload) {
				errs <- "shared bytes differ from the certified payload"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
}
