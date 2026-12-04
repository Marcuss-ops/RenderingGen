// retention.go owns the retention surface of the disk store: access touch,
// explicit delete, and the automatic age/LRU sweep.
//
// Why the store needs a policy at all: this object store is a TRANSFER BUFFER
// between the Producer (77) and the remote Master (51), not a library. The
// Master downloads an object within seconds of the handoff and re-renders;
// nothing reads it weeks later. Without a sweeper the volume only grew
// (measured 24,37 GB on 2026-12-02) because no code path ever removed anything.
//
// Two independent bounds, both gated by the ledger's reference set:
//
//   - MAX AGE removes unreferenced objects untouched for longer than the
//     window. GET/HEAD refresh an object's modification time, so a genuinely
//     reused object (for example a source clip shared by several language
//     runs) stays warm while a one-shot artifact ages out.
//   - MAX BYTES is the safety cap: when the volume still exceeds it, the
//     oldest UNREFERENCED objects are removed first, down to 80% of the cap.
//     Objects younger than the protection window are never evicted by the cap,
//     because a job in flight may still be downloading them.
//
// The reference set is mandatory for either bound. The store is a CAS and
// cannot know which addresses the queue ledger still owns; age and recency are
// not ownership. A sweep without references is refused (ErrEmptyReferenceSet),
// and an address in the set is never deleted, whatever its age or the volume
// pressure. Staging files are the only exception: they are interrupted writes,
// never addressable objects.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// touchInterval throttles the mtime refresh on GET/HEAD. A busy object would
// otherwise pay a file-metadata write per request; ten minutes is far below any
// realistic MAX AGE while staying invisible on the hot read path.
const touchInterval = 10 * time.Minute

// SweepOptions configures one automatic retention pass. Zero values disable the
// corresponding bound.
type SweepOptions struct {
	// MaxAge removes objects not touched within this window.
	MaxAge time.Duration
	// MaxBytes is the volume cap. When exceeded, the oldest objects are
	// removed until the store is down to 80% of the cap.
	MaxBytes int64
	// ProtectAge shields recently written/downloaded objects from the LRU cap.
	// Zero means one hour.
	ProtectAge time.Duration
	// Pinned is the set of content addresses no retention pass may delete.
	// It protects shared assets that outlive a single job — the canonical
	// Inter/Inter-Bold fonts are the measured case: they are reused by many
	// renders, can sit untouched longer than MaxAge, and losing them fails
	// every later job that needs them. Keys must be canonical content
	// addresses; ParsePinnedKeys validates the operator input.
	Pinned map[string]struct{}
	// Referenced is the set of content addresses the queue ledger still owns
	// (the same export the reference-driven GC consumes). It is required when
	// MaxAge or MaxBytes is set: deleting by age without it is exactly the
	// referential-integrity failure this gate exists to prevent. An address in
	// this set is never evicted, whatever its age or the volume pressure.
	Referenced map[string]struct{}
	// ReferencedModTime is when the reference export was produced. The set is
	// a claim about the ledger at that moment; a stale claim does not protect
	// rows written after it.
	ReferencedModTime time.Time
	// MaxReferenceAge refuses the pass when the export is older than this.
	// Zero disables the gate; production always sets it (see
	// OBJECTSTORE_REFERENCED_MAX_AGE). A stale pass deletes nothing, exactly
	// like an empty reference set.
	MaxReferenceAge time.Duration
	// Now is the reference clock; zero means time.Now().
	Now time.Time
}

// SweepReport is the outcome of one retention pass.
type SweepReport struct {
	Scanned      int
	DeletedAge   int
	DeletedCap   int
	DeletedStale int
	// KeptPinned counts objects the age/LRU bounds wanted to remove but the
	// Pinned set protected. It makes a pinned set that is shielding real
	// garbage visible instead of silent.
	KeptPinned int
	// KeptReferenced counts objects protected by the queue ledger's reference
	// set. A large number is normal: those bytes are owned output, not garbage.
	KeptReferenced int
	FreedBytes     int64
	BytesAfter     int64
}

// ParsePinnedKeys parses a comma/whitespace/newline separated list of content
// addresses. An invalid key is an error, never silently ignored: a typo in a
// pinned font address would otherwise only surface after the TTL removed it.
func ParsePinnedKeys(raw string) (map[string]struct{}, error) {
	pinned := make(map[string]struct{})
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' || r == ' '
	}) {
		if !CanonicalContentAddress(field) {
			return nil, fmt.Errorf("invalid pinned content address %q: want 64 lowercase hex characters", field)
		}
		pinned[field] = struct{}{}
	}
	return pinned, nil
}

// Delete removes one object by content address. It is idempotent: deleting an
// absent object succeeds, because the caller asked for the address to be gone,
// not for a specific file to have existed.
func (s *Store) Delete(key string) error {
	if !CanonicalContentAddress(key) {
		return fmt.Errorf("%w: %q", ErrInvalidContentAddress, key)
	}
	if err := os.Remove(s.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Touch refreshes the object's modification time so retention treats it as
// recently used. It is throttled and best-effort: a failed chtimes must never
// fail a download.
func (s *Store) Touch(key string) error {
	if !CanonicalContentAddress(key) {
		return fmt.Errorf("%w: %q", ErrInvalidContentAddress, key)
	}
	if s == nil || s.dir == "" {
		return ErrNotFound
	}
	p := s.path(key)
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	if time.Since(info.ModTime()) < touchInterval {
		return nil
	}
	now := time.Now()
	return os.Chtimes(p, now, now)
}

// Sweep applies the age and LRU bounds. It never touches staging files younger
// than one hour; older ".object-*" leftovers are interrupted uploads.
func (s *Store) Sweep(opts SweepOptions) (SweepReport, error) {
	var report SweepReport
	if s == nil || s.dir == "" {
		return report, nil
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if opts.MaxAge > 0 || opts.MaxBytes > 0 {
		if len(opts.Referenced) == 0 {
			return report, ErrEmptyReferenceSet
		}
		if err := checkReferenceFreshness(opts.ReferencedModTime, opts.MaxReferenceAge, now); err != nil {
			return report, err
		}
	}
	protect := opts.ProtectAge
	if protect <= 0 {
		protect = time.Hour
	}
	ageCutoff := now
	if opts.MaxAge > 0 {
		ageCutoff = now.Add(-opts.MaxAge)
	}
	protectedCutoff := now.Add(-protect)

	type candidate struct {
		path    string
		size    int64
		modTime time.Time
	}
	var candidates []candidate
	var referencedBytes int64
	var pinnedBytes int64

	root := filepath.Join(s.dir, "objects")
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		name := d.Name()
		if strings.HasPrefix(name, stagingPrefix) {
			if info.ModTime().After(protectedCutoff) {
				return nil
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("sweep staging file %s: %w", path, err)
			}
			report.DeletedStale++
			report.FreedBytes += info.Size()
			return nil
		}
		report.Scanned++
		if _, ok := opts.Pinned[name]; ok {
			// Pinned objects are never age- or LRU-evicted. Their bytes still
			// count toward the volume, so the cap keeps evicting unpinned
			// objects around them instead of pretending they do not exist.
			report.KeptPinned++
			pinnedBytes += info.Size()
			return nil
		}
		if _, ok := opts.Referenced[name]; ok {
			// Ledger-owned output is not garbage, however old it is. This is
			// the lifecycle guarantee a TTL alone cannot provide.
			report.KeptReferenced++
			referencedBytes += info.Size()
			return nil
		}
		if opts.MaxAge > 0 && info.ModTime().Before(ageCutoff) {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("sweep expired object %s: %w", path, err)
			}
			report.DeletedAge++
			report.FreedBytes += info.Size()
			return nil
		}
		candidates = append(candidates, candidate{path: path, size: info.Size(), modTime: info.ModTime()})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		return report, walkErr
	}

	total := pinnedBytes + referencedBytes
	for _, c := range candidates {
		total += c.size
	}
	if opts.MaxBytes <= 0 || total <= opts.MaxBytes {
		report.BytesAfter = total
		return report, nil
	}
	// LRU: oldest first, never an object inside the protection window.
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].modTime.Before(candidates[j].modTime) })
	target := opts.MaxBytes * 8 / 10
	for _, c := range candidates {
		if total <= target {
			break
		}
		if c.modTime.After(protectedCutoff) {
			continue
		}
		if err := os.Remove(c.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return report, fmt.Errorf("sweep LRU object %s: %w", c.path, err)
		}
		total -= c.size
		report.DeletedCap++
		report.FreedBytes += c.size
	}
	report.BytesAfter = total
	return report, nil
}
