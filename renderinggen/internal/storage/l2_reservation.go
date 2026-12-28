package storage

// l2_reservation.go owns the per-filesystem admission ledger for L2 writes.
//
// The cache budget is a logical cap, not a disk reservation: two concurrent
// installs can both pass `admissible` and fill the volume before either evicts,
// leaving no room for the final mux (P77-03/TR-03, 2026-12-26 Lil Baby EP03
// ENOSPC). The ledger is process-global and keyed by the filesystem identity
// (not by directory path) so every shard on the same volume shares the same
// free-space claim.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// MuxHeadroomBytes is kept unreserved by every L2 install: a render that just
// filled the cache must still be able to mux its output and write the receipt.
const MuxHeadroomBytes int64 = 512 << 20

// ErrL2Capacity is returned when the filesystem cannot admit an L2 install
// without starving the mux headroom. Callers can match it with errors.Is to
// propagate a typed refusal to the planner.
var ErrL2Capacity = errors.New("L2 capacity exhausted")

// L2CapacityError carries the measured deficit so the planner can decide when
// to resume after freeing space.
type L2CapacityError struct {
	Path    string
	Free    int64
	Need    int64
	Pending int64
	Deficit int64
}

func (e *L2CapacityError) Error() string {
	return fmt.Sprintf("L2 reservation: %s has %d free bytes, need %d (install %d + mux headroom %d, already reserved %d, deficit %d)",
		e.Path, e.Free, e.Need, e.Need-e.Pending-MuxHeadroomBytes, MuxHeadroomBytes, e.Pending, e.Deficit)
}

func (e *L2CapacityError) Unwrap() error { return ErrL2Capacity }

// l2AvailableBytes is the filesystem probe. A variable so tests can simulate a
// bounded volume without filling the real disk.
var l2AvailableBytes = func(dir string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

// filesystemIdentity returns a stable identity for the filesystem holding dir.
// Two shards under different directories of the same volume resolve to the
// same key.
func filesystemIdentity(dir string) string {
	if info, err := os.Stat(dir); err == nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("dev:%x", st.Dev)
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "path:" + dir
	}
	return "path:" + abs
}

type fsReservation struct {
	// held counts bytes still pending on disk (reserved but not yet written,
	// or written bytes that represent an upcoming rename/mux claim).
	held int64
}

type l2ReservationLedger struct {
	mu   sync.Mutex
	byFS map[string]*fsReservation
}

var l2Reservations = l2ReservationLedger{byFS: make(map[string]*fsReservation)}

// l2Reservation tracks the remaining not-yet-written bytes of an install so
// each written block releases its pending claim without double counting the
// bytes already consumed on disk.
type l2Reservation struct {
	key       string
	fs        *fsReservation
	mu        sync.Mutex
	remaining int64
	released  bool
}

// Consume marks n bytes as written to disk: they no longer need a pending
// reservation because l2AvailableBytes now reflects their disk usage.
func (r *l2Reservation) Consume(n int64) {
	if r == nil || n <= 0 {
		return
	}
	r.mu.Lock()
	if r.released {
		r.mu.Unlock()
		return
	}
	if n > r.remaining {
		n = r.remaining
	}
	r.remaining -= n
	r.mu.Unlock()

	l2Reservations.mu.Lock()
	r.fs.held -= n
	if r.fs.held <= 0 {
		r.fs.held = 0
		if l2Reservations.byFS[r.key] == r.fs {
			delete(l2Reservations.byFS, r.key)
		}
	}
	l2Reservations.mu.Unlock()
}

// Release drops any pending claim. Idempotent and safe to defer on every exit
// path, including sync or rename failures.
func (r *l2Reservation) Release() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.released {
		r.mu.Unlock()
		return
	}
	r.released = true
	remaining := r.remaining
	r.remaining = 0
	r.mu.Unlock()

	l2Reservations.mu.Lock()
	r.fs.held -= remaining
	if r.fs.held <= 0 {
		r.fs.held = 0
		if l2Reservations.byFS[r.key] == r.fs {
			delete(l2Reservations.byFS, r.key)
		}
	}
	l2Reservations.mu.Unlock()
}

// reserveL2Install claims size bytes plus the shared mux headroom on the
// filesystem holding dir. The free-byte probe runs under the ledger lock so
// concurrent reservations cannot both observe the same free bytes.
func reserveL2Install(dir string, size int64) (*l2Reservation, error) {
	if size < 0 {
		return nil, fmt.Errorf("L2 reservation: negative size %d", size)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	key := filesystemIdentity(abs)

	l2Reservations.mu.Lock()
	defer l2Reservations.mu.Unlock()
	fs := l2Reservations.byFS[key]
	if fs == nil {
		fs = &fsReservation{}
		l2Reservations.byFS[key] = fs
	}
	free, err := l2AvailableBytes(abs)
	if err != nil {
		if fs.held == 0 {
			delete(l2Reservations.byFS, key)
		}
		return nil, fmt.Errorf("L2 reservation: statfs %s: %w", abs, err)
	}
	need := MuxHeadroomBytes + fs.held + size
	if free < need {
		if fs.held == 0 {
			delete(l2Reservations.byFS, key)
		}
		return nil, &L2CapacityError{
			Path:    abs,
			Free:    free,
			Need:    need,
			Pending: fs.held,
			Deficit: need - free,
		}
	}
	fs.held += size
	return &l2Reservation{key: key, fs: fs, remaining: size}, nil
}
