package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestL2ReservationIsSharedAndReleased(t *testing.T) {
	dir := t.TempDir()
	shardA := filepath.Join(dir, "89")
	shardB := filepath.Join(dir, "9b")
	if err := os.MkdirAll(shardA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shardB, 0o700); err != nil {
		t.Fatal(err)
	}
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 100, nil }
	t.Cleanup(func() { l2AvailableBytes = old })

	first, err := reserveL2Install(shardA, 100)
	if err != nil {
		t.Fatalf("first reservation: %v", err)
	}
	// A second shard on the same filesystem shares the same ledger entry: it
	// cannot spend the bytes promised to the first reservation or the headroom.
	if _, err := reserveL2Install(shardB, 1); err == nil {
		t.Fatal("a concurrent reservation on another shard of the same volume must fail")
	} else {
		var capacityErr *L2CapacityError
		if !errors.As(err, &capacityErr) || !errors.Is(err, ErrL2Capacity) {
			t.Fatalf("secondary reservation error = %v, want typed L2CapacityError", err)
		}
	}
	first.Release()
	first.Release() // idempotent: a failed commit must not corrupt the ledger
	second, err := reserveL2Install(shardB, 100)
	if err != nil {
		t.Fatalf("reservation after release on other shard: %v", err)
	}
	second.Release()
}

func TestL2ReservationReleaseOnFailedInstall(t *testing.T) {
	dir := t.TempDir()
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 10, nil }
	t.Cleanup(func() { l2AvailableBytes = old })
	d := newDiskCache(dir, 0)

	if _, _, err := d.install("a", 10, func(w io.Writer) (int64, error) { return 10, nil }); err != nil {
		t.Fatalf("install: %v", err)
	}
	// The successful install released its reservation at return.
	res, err := reserveL2Install(dir, 10)
	if err != nil {
		t.Fatalf("ledger leaked after install: %v", err)
	}
	res.Release()

	var wg sync.WaitGroup
	errCh := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := "concurrent"
			if _, _, err := d.install(key, 10, func(w io.Writer) (int64, error) { return 10, nil }); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent installs should serialize through the ledger: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", "a", "a")); err != nil {
		t.Fatalf("installed object missing: %v", err)
	}
}

// TestL2ReservationRejectsBeforeWriteAndCleansUp verifies that a volume which
// cannot host a known-size install refuses it before creating any temp file,
// and that a mid-write error releases the reservation and removes the temp.
func TestL2ReservationRejectsBeforeWriteAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 1024, nil }
	t.Cleanup(func() { l2AvailableBytes = old })
	d := newDiskCache(dir, 0)

	// Size 2048 exceeds the 1024 free bytes after headroom: reject before write.
	called := false
	if _, _, err := d.install("too-big", 2048, func(w io.Writer) (int64, error) {
		called = true
		return 0, nil
	}); !errors.Is(err, ErrL2Capacity) {
		t.Fatalf("install error = %v, want ErrL2Capacity", err)
	}
	if called {
		t.Fatal("write callback must not run when capacity is rejected")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingNamePrefix) {
			t.Fatalf("orphan staging temp after refusal: %s", e.Name())
		}
	}

	// Simulate a writer failing after 10 MiB: the reservation must be released
	// and the temp file removed so the next install can proceed.
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 16<<20, nil }
	_, _, err = d.install("failing", 12<<20, func(w io.Writer) (int64, error) {
		chunk := make([]byte, 10<<20)
		n, writeErr := w.Write(chunk)
		if writeErr != nil {
			return int64(n), writeErr
		}
		return int64(n), errors.New("simulated crash after 10 MiB")
	})
	if err == nil || !strings.Contains(err.Error(), "simulated crash") {
		t.Fatalf("failing install error = %v", err)
	}
	res, err := reserveL2Install(dir, 16<<20-1)
	if err != nil {
		t.Fatalf("reservation leaked after failed write: %v", err)
	}
	res.Release()
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingNamePrefix) {
			t.Fatalf("orphan staging temp after failed write: %s", e.Name())
		}
	}
}

// TestL2ReservationUnknownSizeDoesNotDoubleCount verifies that an unknown-size
// stream charges only the mux headroom after its temp bytes already consumed
// disk space.
func TestL2ReservationUnknownSizeDoesNotDoubleCount(t *testing.T) {
	dir := t.TempDir()
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 4096, nil }
	t.Cleanup(func() { l2AvailableBytes = old })
	d := newDiskCache(dir, 0)

	// 2048 bytes fit inside the 4096-byte reserve after headroom. Charging the
	// size twice (once for the existing temp, once for the commit claim) would
	// wrongly refuse this install.
	if _, _, err := d.install("unknown", -1, func(w io.Writer) (int64, error) {
		n, err := w.Write(make([]byte, 2048))
		return int64(n), err
	}); err != nil {
		t.Fatalf("unknown-size install within budget: %v", err)
	}
}

// TestL2ReservationOnBoundedVolume is opt-in: set VELOX_L2_TEST_VOLUME to a
// small mounted filesystem (for example a 64 MiB tmpfs) to prove the real
// statfs path refuses an install before the final mux can be starved.
func TestL2ReservationOnBoundedVolume(t *testing.T) {
	volume := os.Getenv("VELOX_L2_TEST_VOLUME")
	if strings.TrimSpace(volume) == "" {
		t.Skip("VELOX_L2_TEST_VOLUME is not set")
	}
	dir := filepath.Join(volume, "assets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	release, err := reserveL2Install(dir, 1024)
	if err == nil {
		release.Release()
		t.Fatalf("a %d-byte-bounded volume must refuse an install without mux headroom", MuxHeadroomBytes)
	}
	if !strings.Contains(err.Error(), "mux headroom") {
		t.Fatalf("unexpected bounded-volume refusal: %v", err)
	}
}
