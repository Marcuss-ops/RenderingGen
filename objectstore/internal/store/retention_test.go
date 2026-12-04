package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// unrelatedReferences is a valid, non-empty reference set that does not name
// any object a test creates. Eviction requires a reference set; tests that are
// not about ledger protection use this to satisfy the gate.
func unrelatedReferences() map[string]struct{} {
	return map[string]struct{}{strings.Repeat("f", 64): {}}
}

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

	report, err := s.Sweep(SweepOptions{MaxAge: 24 * time.Hour, Referenced: unrelatedReferences(), Now: now})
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

	report, err := s.Sweep(SweepOptions{MaxBytes: 600, ProtectAge: time.Hour, Referenced: unrelatedReferences(), Now: now})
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

// TestSweepKeepsPinnedExpiredObject pins the font-protection contract: an
// object in the Pinned set survives MAX AGE even after sitting untouched for
// longer than the window (shared assets are reused across jobs), while an
// unpinned object of the same age is removed.
func TestSweepKeepsPinnedExpiredObject(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	pinned := putRetentionObject(t, s, "canonical-font", now.Add(-30*time.Hour))
	expired := putRetentionObject(t, s, "one-shot-artifact", now.Add(-30*time.Hour))

	report, err := s.Sweep(SweepOptions{
		MaxAge:     24 * time.Hour,
		Pinned:     map[string]struct{}{pinned: {}},
		Referenced: unrelatedReferences(),
		Now:        now,
	})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.DeletedAge != 1 || report.KeptPinned != 1 {
		t.Fatalf("report = %+v, want one expired and one pinned object", report)
	}
	if _, _, err := s.Open(pinned); err != nil {
		t.Fatalf("the pinned font must survive the TTL: %v", err)
	}
	if _, _, err := s.Open(expired); err == nil {
		t.Fatal("the unpinned expired object must be gone")
	}
}

// TestSweepLRUCapNeverEvictsPinnedObject keeps the cap honest: pinned bytes
// count toward the volume, so the oldest unpinned objects are evicted around
// the pinned asset, never the pinned asset itself.
func TestSweepLRUCapNeverEvictsPinnedObject(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	pinned := putRetentionObject(t, s, string(bytes.Repeat([]byte("p"), 400)), now.Add(-6*time.Hour))
	old1 := putRetentionObject(t, s, string(bytes.Repeat([]byte("a"), 400)), now.Add(-5*time.Hour))
	old2 := putRetentionObject(t, s, string(bytes.Repeat([]byte("b"), 400)), now.Add(-4*time.Hour))

	report, err := s.Sweep(SweepOptions{
		MaxBytes:   500,
		ProtectAge: time.Hour,
		Pinned:     map[string]struct{}{pinned: {}},
		Referenced: unrelatedReferences(),
		Now:        now,
	})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.KeptPinned != 1 || report.DeletedCap != 2 {
		t.Fatalf("report = %+v, want one pinned kept and the two unpinned evicted", report)
	}
	if _, _, err := s.Open(pinned); err != nil {
		t.Fatalf("the pinned font must survive the LRU cap: %v", err)
	}
	if report.BytesAfter != 400 {
		t.Fatalf("BytesAfter = %d, want pinned bytes only (400)", report.BytesAfter)
	}
	_, _, err1 := s.Open(old1)
	_, _, err2 := s.Open(old2)
	if err1 == nil || err2 == nil {
		t.Fatalf("the oldest unpinned objects must be evicted (old1 err=%v, old2 err=%v)", err1, err2)
	}
}

func TestParsePinnedKeys(t *testing.T) {
	first := strings.Repeat("a", 64)
	second := strings.Repeat("b", 64)
	pinned, err := ParsePinnedKeys(" " + first + ",\n" + second + "\n")
	if err != nil {
		t.Fatalf("ParsePinnedKeys: %v", err)
	}
	if len(pinned) != 2 {
		t.Fatalf("parsed %d keys, want 2", len(pinned))
	}
	if _, err := ParsePinnedKeys("not-a-content-address"); err == nil || !strings.Contains(err.Error(), "invalid pinned content address") {
		t.Fatalf("malformed key error = %v, want a typed rejection", err)
	}
	if _, err := ParsePinnedKeys(strings.ToUpper(first)); err == nil {
		t.Fatal("uppercase hex must be rejected, not normalised")
	}
}

// TestSweepRefusesWithoutReferenceSet is the fail-closed contract: an age or
// size bound with no ledger export cannot know which objects are owned, so the
// sweep refuses instead of treating age as ownership.
func TestSweepRefusesWithoutReferenceSet(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	key := putRetentionObject(t, s, "cannot-be-proven-garbage", now.Add(-30*time.Hour))

	report, err := s.Sweep(SweepOptions{MaxAge: 24 * time.Hour, Now: now})
	if !errors.Is(err, ErrEmptyReferenceSet) {
		t.Fatalf("Sweep error = %v, want ErrEmptyReferenceSet", err)
	}
	if report.DeletedAge+report.DeletedCap != 0 {
		t.Fatalf("refused sweep deleted objects: %+v", report)
	}
	if _, _, err := s.Open(key); err != nil {
		t.Fatalf("an object must survive a refused sweep: %v", err)
	}
}

// TestSweepRefusesStaleReferenceSet is the freshness gate: an export older than
// the allowed window is not a set of references. Rows written after the export
// name addresses it cannot protect, so the pass deletes nothing at all.
func TestSweepRefusesStaleReferenceSet(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	key := putRetentionObject(t, s, "owned-by-a-row-written-after-the-export", now.Add(-30*time.Hour))

	report, err := s.Sweep(SweepOptions{
		MaxAge:            24 * time.Hour,
		Referenced:        unrelatedReferences(),
		ReferencedModTime: now.Add(-2 * time.Hour),
		MaxReferenceAge:   time.Hour,
		Now:               now,
	})
	if !errors.Is(err, ErrStaleReferenceSet) {
		t.Fatalf("Sweep error = %v, want ErrStaleReferenceSet", err)
	}
	if report.DeletedAge+report.DeletedCap != 0 {
		t.Fatalf("refused sweep deleted objects: %+v", report)
	}
	if _, _, err := s.Open(key); err != nil {
		t.Fatalf("an object must survive a stale-export sweep: %v", err)
	}
}

// TestSweepRefusesUnknownReferenceAge keeps the gate fail-closed: a caller that
// cannot say when the export was produced cannot prove the set is current.
func TestSweepRefusesUnknownReferenceAge(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	key := putRetentionObject(t, s, "cannot-prove-freshness", now.Add(-30*time.Hour))

	if _, err := s.Sweep(SweepOptions{
		MaxAge:          24 * time.Hour,
		Referenced:      unrelatedReferences(),
		MaxReferenceAge: time.Hour,
		Now:             now,
	}); !errors.Is(err, ErrStaleReferenceSet) {
		t.Fatalf("Sweep error = %v, want ErrStaleReferenceSet", err)
	}
	if _, _, err := s.Open(key); err != nil {
		t.Fatalf("an object must survive a refused sweep: %v", err)
	}
}

// TestCollectGarbageRefusesStaleReferenceSet applies the same contract to the
// one-shot collector: -delete on a stale export would remove objects whose
// ledger rows were written after the snapshot.
func TestCollectGarbageRefusesStaleReferenceSet(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	key := putRetentionObject(t, s, "only-looks-like-an-orphan", now.Add(-48*time.Hour))

	report, err := s.CollectGarbage(GCOptions{
		Referenced:        unrelatedReferences(),
		Delete:            true,
		ReferencedModTime: now.Add(-48 * time.Hour),
		MaxReferenceAge:   24 * time.Hour,
		Now:               now,
	})
	if !errors.Is(err, ErrStaleReferenceSet) {
		t.Fatalf("CollectGarbage error = %v, want ErrStaleReferenceSet", err)
	}
	if report.Deleted != 0 {
		t.Fatalf("stale collection deleted %d objects", report.Deleted)
	}
	if _, _, err := s.Open(key); err != nil {
		t.Fatalf("an object must survive a stale-export collection: %v", err)
	}
}

// TestReferenceAgeReportsExportAge pins the observable freshness value: the
// service logs it and an operator checks it before -gc -delete.
func TestReferenceAgeReportsExportAge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "referenced-keys.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("a", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(path, now.Add(-90*time.Minute), now.Add(-90*time.Minute)); err != nil {
		t.Fatal(err)
	}
	age, err := ReferenceAge(path, now)
	if err != nil {
		t.Fatalf("ReferenceAge: %v", err)
	}
	if age < 89*time.Minute || age > 91*time.Minute {
		t.Fatalf("age = %s, want about 90m", age)
	}
	if _, err := ReferenceAge(filepath.Join(dir, "missing.txt"), now); err == nil {
		t.Fatal("a missing export must not report an age")
	}
}

// TestSweepKeepsReferencedExpiredObject pins the lifecycle guarantee: a ledger
// address is never removed by age, even when an unreferenced object of the same
// age is.
func TestSweepKeepsReferencedExpiredObject(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	referenced := putRetentionObject(t, s, "ledger-owned-output", now.Add(-30*time.Hour))
	expired := putRetentionObject(t, s, "unreferenced-orphan", now.Add(-30*time.Hour))

	report, err := s.Sweep(SweepOptions{
		MaxAge:     24 * time.Hour,
		Referenced: map[string]struct{}{referenced: {}},
		Now:        now,
	})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.DeletedAge != 1 || report.KeptReferenced != 1 {
		t.Fatalf("report = %+v, want one expired and one referenced object", report)
	}
	if _, _, err := s.Open(referenced); err != nil {
		t.Fatalf("the ledger-referenced object must survive the TTL: %v", err)
	}
	if _, _, err := s.Open(expired); err == nil {
		t.Fatal("the unreferenced expired object must be gone")
	}
}

// TestSweepLRUCapKeepsReferencedObject pins the cap half: referenced bytes
// count toward the volume, so the oldest unreferenced objects are evicted
// around them, never the referenced object itself.
func TestSweepLRUCapKeepsReferencedObject(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	referenced := putRetentionObject(t, s, string(bytes.Repeat([]byte("r"), 400)), now.Add(-6*time.Hour))
	old1 := putRetentionObject(t, s, string(bytes.Repeat([]byte("a"), 400)), now.Add(-5*time.Hour))
	old2 := putRetentionObject(t, s, string(bytes.Repeat([]byte("b"), 400)), now.Add(-4*time.Hour))

	report, err := s.Sweep(SweepOptions{
		MaxBytes:   500,
		ProtectAge: time.Hour,
		Referenced: map[string]struct{}{referenced: {}},
		Now:        now,
	})
	if err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if report.KeptReferenced != 1 || report.DeletedCap != 2 {
		t.Fatalf("report = %+v, want one referenced kept and the two unreferenced evicted", report)
	}
	if report.BytesAfter != 400 {
		t.Fatalf("BytesAfter = %d, want referenced bytes only (400)", report.BytesAfter)
	}
	if _, _, err := s.Open(referenced); err != nil {
		t.Fatalf("the ledger-referenced object must survive the LRU cap: %v", err)
	}
	_, _, err1 := s.Open(old1)
	_, _, err2 := s.Open(old2)
	if err1 == nil || err2 == nil {
		t.Fatalf("the oldest unreferenced objects must be evicted (old1 err=%v, old2 err=%v)", err1, err2)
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
