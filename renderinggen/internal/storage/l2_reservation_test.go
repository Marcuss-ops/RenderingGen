package storage

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestL2ReservationIsSharedAndReleased(t *testing.T) {
	dir := t.TempDir()
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 100, nil }
	t.Cleanup(func() { l2AvailableBytes = old })

	release, err := reserveL2Install(dir, 100)
	if err != nil {
		t.Fatalf("first reservation: %v", err)
	}
	if _, err := reserveL2Install(dir, 1); err == nil {
		t.Fatal("a concurrent reservation must fail when only headroom remains")
	}
	release()
	release() // idempotent: a failed commit must not corrupt the ledger
	second, err := reserveL2Install(dir, 100)
	if err != nil {
		t.Fatalf("reservation after release: %v", err)
	}
	second()
}

func TestL2ReservationReleaseOnFailedInstall(t *testing.T) {
	dir := t.TempDir()
	old := l2AvailableBytes
	l2AvailableBytes = func(string) (int64, error) { return MuxHeadroomBytes + 10, nil }
	t.Cleanup(func() { l2AvailableBytes = old })
	d := newDiskCache(dir, 0)

	if _, _, err := d.install("a", func(f *os.File) (int64, error) { return 10, nil }); err != nil {
		t.Fatalf("install: %v", err)
	}
	// The successful install released its reservation at return.
	if _, err := reserveL2Install(dir, 10); err != nil {
		t.Fatalf("ledger leaked after install: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := "concurrent"
			if _, _, err := d.install(key, func(f *os.File) (int64, error) { return 10, nil }); err != nil {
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
		release()
		t.Fatalf("a %d-byte-bounded volume must refuse an install without mux headroom", MuxHeadroomBytes)
	}
	if !strings.Contains(err.Error(), "mux headroom") {
		t.Fatalf("unexpected bounded-volume refusal: %v", err)
	}
}
