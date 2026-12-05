// gc.go owns orphan collection for the content-addressed store.
//
// The store is a CAS: an object is identified by its bytes, not by the job
// that produced it. Publication writes the bytes first (streaming) and the
// queue ledger row last, so a crash or a rejected job can leave an address
// that no row references. Those bytes are not corruption — they are simply
// unreachable — but nothing ever removed them, so the volume grew with every
// failed publication.
//
// Collection is reference-driven and conservative:
//
//   - the caller supplies the REFERENCED addresses (the queue exports them from
//     the ledger; see queue/cmd/artifact-keys);
//   - an address in that set is never deleted, whatever its age;
//   - an unreferenced object younger than the retention window is reported but
//     kept, because a publication can still be in flight;
//   - the default is a DRY RUN: deletion is an explicit second step.
//
// The store deliberately does not invent a retention policy. The operator owns
// how long an object must be unreferenced before it is garbage.
package store

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// GCOptions configures one collection pass.
type GCOptions struct {
	// Referenced is the set of content addresses the ledger still owns. It is
	// required: collecting with an empty set would delete every object, which
	// is a catastrophic typo, not a policy.
	Referenced map[string]struct{}
	// Pinned is the set of content addresses no collection pass may delete.
	// It is the same invariant SweepOptions.Pinned enforces: shared assets
	// (the canonical fonts are the measured case) outlive any single job and
	// are not necessarily named by a ledger row. A one-shot `-gc -delete` that
	// ignored this set would delete them even though the automatic sweep
	// protects them.
	Pinned map[string]struct{}
	// Delete actually removes unreferenced objects. False is the dry run.
	Delete bool
	// MinAge protects recently written objects from deletion. An object is
	// eligible only when it has been unreferenced-looking for at least this
	// long. Zero makes every unreferenced object eligible.
	MinAge time.Duration
	// ReferencedModTime is when the reference export was produced. It is
	// required when MaxReferenceAge is set.
	ReferencedModTime time.Time
	// MaxReferenceAge refuses the pass when the export is older than this.
	// Zero disables the gate (only for callers that do not delete by age).
	MaxReferenceAge time.Duration
	// Now is the reference clock; zero means time.Now().
	Now time.Time
}

// GCObject describes one collected or reported object.
type GCObject struct {
	Key       string
	Path      string
	SizeBytes int64
	ModTime   time.Time
	Reason    string
}

// GCReport is the outcome of a collection pass. Deleted is zero in a dry run.
type GCReport struct {
	Scanned     int
	Referenced  int
	KeptPinned  int
	KeptYoung   int
	Orphans     []GCObject
	OrphanBytes int64
	Deleted     int
	DeletedSize int64
	// Staging lists leftover ".object-*" upload files. They are interrupted
	// writes, never addressable objects, and follow the same age rule.
	Staging []GCObject
}

// ErrEmptyReferenceSet refuses a collection pass with no references. Deleting
// every object because the export file was empty is not a recoverable mistake.
var ErrEmptyReferenceSet = errors.New("objectstore: refusing to collect garbage with an empty reference set")

// ErrStaleReferenceSet refuses a collection pass whose export is older than the
// allowed window. An empty set is rejected for the same reason a stale one is:
// a reference list is only a claim about the ledger AT the moment it was
// produced. Rows written after that moment name addresses the file cannot
// protect, they look unreferenced, and age-based deletion removes bytes a job
// still owns.
var ErrStaleReferenceSet = errors.New("objectstore: refusing to collect garbage with a stale reference set")

// checkReferenceFreshness enforces the age gate shared by the automatic sweep
// and the one-shot collector. maxAge <= 0 disables the gate; with a window set,
// an unknown age is stale too (fail closed: a caller that cannot prove the
// export's age cannot prove the set is current).
func checkReferenceFreshness(modTime time.Time, maxAge time.Duration, now time.Time) error {
	if maxAge <= 0 {
		return nil
	}
	if modTime.IsZero() {
		return fmt.Errorf("%w: the export's age is unknown", ErrStaleReferenceSet)
	}
	age := now.Sub(modTime)
	if age < 0 {
		// A clock skew (or a file restored with a future mtime) is not a
		// staleness proof; treat it as fresh instead of deleting on a guess.
		age = 0
	}
	if age > maxAge {
		return fmt.Errorf("%w: the export is %s old, maximum is %s", ErrStaleReferenceSet, age.Round(time.Second), maxAge)
	}
	return nil
}

// ReferenceModTime is the export's modification time, i.e. when the queue
// produced this reference set. Callers pass it to Sweep/CollectGarbage so the
// store can refuse a stale set without knowing where the file lives.
func ReferenceModTime(path string) (time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// ReferenceAge reports how old the export is at `now`. It is the value the
// service logs on every pass (`referenced_export_age_seconds`) and the number an
// operator checks before running `-gc -delete`.
func ReferenceAge(path string, now time.Time) (time.Duration, error) {
	modTime, err := ReferenceModTime(path)
	if err != nil {
		return 0, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	age := now.Sub(modTime)
	if age < 0 {
		age = 0
	}
	return age, nil
}

// CollectGarbage reports (and, with Delete, removes) every object that the
// referenced set does not own. The walk is deliberately shaped like Scan: it
// never trusts a filename to be a canonical address, so a malformed or
// misplaced file is collected instead of being silently ignored.
func (s *Store) CollectGarbage(opts GCOptions) (GCReport, error) {
	if len(opts.Referenced) == 0 {
		return GCReport{}, ErrEmptyReferenceSet
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if err := checkReferenceFreshness(opts.ReferencedModTime, opts.MaxReferenceAge, now); err != nil {
		return GCReport{}, err
	}
	cutoff := now.Add(-opts.MinAge)
	var report GCReport

	root := filepath.Join(s.dir, "objects")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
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
			if opts.MinAge > 0 && info.ModTime().After(cutoff) {
				report.KeptYoung++
				return nil
			}
			report.Staging = append(report.Staging, GCObject{
				Key: name, Path: path, SizeBytes: info.Size(), ModTime: info.ModTime(),
				Reason: "interrupted upload staging file",
			})
			if opts.Delete {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove staging file %s: %w", path, err)
				}
				report.Deleted++
				report.DeletedSize += info.Size()
			}
			return nil
		}

		report.Scanned++
		if _, ok := opts.Pinned[name]; ok {
			// A pinned address is never collected, even when no ledger row
			// names it. This is the same contract the automatic sweep
			// enforces; keeping the two paths consistent is what makes the
			// pinned set a property of the store rather than of one caller.
			report.KeptPinned++
			return nil
		}
		if _, ok := opts.Referenced[name]; ok && CanonicalContentAddress(name) && filepath.Base(filepath.Dir(path)) == name[:2] {
			report.Referenced++
			return nil
		}
		if opts.MinAge > 0 && info.ModTime().After(cutoff) {
			report.KeptYoung++
			return nil
		}
		reason := "no ledger row references this address"
		switch {
		case !CanonicalContentAddress(name):
			reason = "filename is not a canonical content address"
		case filepath.Base(filepath.Dir(path)) != name[:2]:
			reason = fmt.Sprintf("object is stored under shard %q, but its address says %q", filepath.Base(filepath.Dir(path)), name[:2])
		}
		report.Orphans = append(report.Orphans, GCObject{
			Key: name, Path: path, SizeBytes: info.Size(), ModTime: info.ModTime(), Reason: reason,
		})
		report.OrphanBytes += info.Size()
		if opts.Delete {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove orphan %s: %w", path, err)
			}
			report.Deleted++
			report.DeletedSize += info.Size()
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		return report, err
	}
	return report, nil
}

// LoadReferencedKeys reads one content address per line. Blank lines and lines
// starting with '#' are ignored, so the queue export can carry a header. A
// non-canonical entry is an error: silently dropping it would turn a typo into
// a deletion of the exact object the operator meant to protect.
func LoadReferencedKeys(path string) (map[string]struct{}, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	keys := make(map[string]struct{})
	scanner := bufio.NewScanner(file)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if !CanonicalContentAddress(text) {
			return nil, fmt.Errorf("%s:%d: %q is not a canonical sha256 content address", path, line, text)
		}
		keys[text] = struct{}{}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}
