package storage

import (
	"bytes"
	"context"
	"testing"
)

// BenchmarkGetFanOut measures many goroutines resolving the same L1-resident
// object. The interesting number is B/op: a per-caller copy of the payload
// shows up as one payload-sized allocation per iteration even though the bytes
// are immutable and already in RAM.
func BenchmarkGetFanOut(b *testing.B) {
	ctx := context.Background()
	payload := bytes.Repeat([]byte("x"), 64<<10)
	hash := Hash(payload)
	backend := NewMemory()
	if err := backend.Store(ctx, hash, payload); err != nil {
		b.Fatal(err)
	}
	c := New(backend, Options{L1MaxBytes: 1 << 20, L2Dir: b.TempDir()})
	if _, err := c.Get(ctx, hash); err != nil {
		b.Fatalf("warm L1: %v", err)
	}
	if _, ok := c.l1.Get(hash); !ok {
		b.Fatal("object was not admitted to L1")
	}

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			data, err := c.Get(ctx, hash)
			if err != nil {
				b.Errorf("Get: %v", err)
				return
			}
			if len(data) != len(payload) {
				b.Errorf("Get returned %d bytes, want %d", len(data), len(payload))
				return
			}
		}
	})
}
