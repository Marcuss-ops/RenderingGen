// retention.go owns the retention surface of the disk store: access touch,
// explicit delete, and the automatic age/LRU sweep.
//
// Why the store needs a policy at all: this object store is a TRANSFER BUFFER
// between the Producer (77) and the remote Master (51), not a library. The
// Master downloads an object within seconds of the handoff and re-renders;
// nothing reads it weeks later. Without a sweeper the volume only grew
// (measured 24,37 GB on 2026-12-02) because no code path ever removed anything.
//
// Two independent bounds, both safe by construction:
//
//   - MAX AGE removes anything untouched for longer than the window. GET/HEAD
//     refresh an object's modification time, so a genuinely reused object
//     (for example a source clip shared by several language runs) stays warm
//     while a one-shot artifact ages out.
//   - MAX BYTES is the safety cap: when the volume still exceeds it, the
//     oldest objects are removed first, down to 80% of the cap. Objects younger
//     than the protection window are never evicted by the cap, because a job
//     in flight may still be downloading them.
//
// Eviction is always safe for consumers: a cache miss is a HEAD miss and the
// producer re-publishes, so an evicted object is regenerable state, never
// corruption.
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
	// Now is the reference clock; zero means time.Now().
	Now time.Time
}

// SweepReport is the outcome of one retention pass.
type SweepReport struct {
	Scanned      int
	DeletedAge   int
	DeletedCap   int
	DeletedStale int
	FreedBytes   int64
	BytesAfter   int64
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

	var total int64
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
