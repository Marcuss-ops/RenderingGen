package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putRetentionObject(t *testing.T, s *Store, payload string, modTime time.Time) string {
	t.Helper()
	data := []byte(payload)
	key := digestOf(data)
	if err := s.Put(key, data); err != nil {
		t.Fatalf("put %q: %v", payload, err)
	}
	path := s.path(key)
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
	return key
}

// TestSweepRemovesExpiredAndKeepsTouchedObjects is the TTL contract: an object
// not read within MAX AGE is removed, one read recently (or freshly written) is
// kept, and an orphan staging file older than the protection window goes away.
func TestSweepRemovesExpiredAndKeepsTouchedObjects(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	expired := putRetentionObject(t, s, "expired-object", now.Add(-30*time.Hour))
	fresh := putRetentionObject(t, s, "fresh-object", now.Add(-1*time.Hour))

	staging := filepath.Join(s.dir, "objects", "aa", stagingPrefix+"orphan")
	if err := os.MkdirAll(filepath.Dir(staging), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("half-written"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staging, now.Add(-3*time.Hour), now.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}

	report, err := s.Sweep(SweepOptions{MaxAge: 24 * time.Hour, Now: now})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.DeletedAge != 1 || report.DeletedStale != 1 {
		t.Fatalf("report = %+v, want one expired object and one orphan staging file", report)
	}
	if _, _, err := s.Open(expired); err == nil {
		t.Fatal("the expired object must be gone")
	}
	if _, _, err := s.Open(fresh); err != nil {
		t.Fatalf("the fresh object must be kept: %v", err)
	}
}

// TestSweepLRUCapRemovesOldestAndProtectsYoungObjects pins the safety cap: above
// MAX BYTES the oldest objects are removed down to 80% of the cap, but an object
// younger than the protection window is never evicted.
func TestSweepLRUCapRemovesOldestAndProtectsYoungObjects(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	old1 := putRetentionObject(t, s, string(bytes.Repeat([]byte("a"), 400)), now.Add(-5*time.Hour))
	old2 := putRetentionObject(t, s, string(bytes.Repeat([]byte("b"), 400)), now.Add(-4*time.Hour))
	protected := putRetentionObject(t, s, string(bytes.Repeat([]byte("c"), 400)), now.Add(-10*time.Minute))

	report, err := s.Sweep(SweepOptions{MaxBytes: 600, ProtectAge: time.Hour, Now: now})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.DeletedCap == 0 {
		t.Fatalf("report = %+v, want the cap to evict the oldest objects", report)
	}
	if _, _, err := s.Open(protected); err != nil {
		t.Fatalf("an object younger than the protection window must survive the cap: %v", err)
	}
	_, _, err1 := s.Open(old1)
	_, _, err2 := s.Open(old2)
	if err1 == nil || err2 == nil {
		t.Fatalf("the oldest objects must be evicted first (old1 err=%v, old2 err=%v)", err1, err2)
	}
}

// TestTouchRefreshesAgingObject proves the reuse signal the TTL depends on: a
// read after the throttle window refreshes mtime, so a reused object never
// expires.
func TestTouchRefreshesAgingObject(t *testing.T) {
	s := New(t.TempDir())
	key := putRetentionObject(t, s, "touched-object", time.Now().Add(-time.Hour))
	if err := s.Touch(key); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if _, _, modTime, err := s.Get(key); err != nil {
		t.Fatal(err)
	} else if time.Since(modTime) > time.Minute {
		t.Fatalf("Touch did not refresh mtime (still %s old)", time.Since(modTime))
	}
}

// TestDeleteIsIdempotent covers the post-job release contract: delete succeeds
// the first time and stays a no-op afterwards.
func TestDeleteIsIdempotent(t *testing.T) {
	s := New(t.TempDir())
	key := putRetentionObject(t, s, "one-shot", time.Now())
	if err := s.Delete(key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, _, err := s.Open(key); err == nil {
		t.Fatal("the object must be gone")
	}
	if err := s.Delete(key); err != nil {
		t.Fatalf("a repeated Delete must succeed: %v", err)
	}
}
