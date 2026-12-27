package storage

// l2_reservation.go owns the per-filesystem admission ledger for L2 writes.
//
// The cache budget is a logical cap, not a disk reservation: two concurrent
// installs can both pass `admissible` and fill the volume before either evicts,
// leaving no room for the final mux (P77-03/TR-03, 2026-12-26 Lil Baby EP03
// ENOSPC). The ledger is process-global and keyed by the filesystem root so
// every cache instance in this worker shares the same free-space claim.

import (
	"fmt"
	"path/filepath"
	"sync"
	"syscall"
)

// MuxHeadroomBytes is kept unreserved by every L2 install: a render that just
// filled the cache must still be able to mux its output and write the receipt.
const MuxHeadroomBytes int64 = 512 << 20

// l2AvailableBytes is the filesystem probe. A variable so tests can simulate a
// bounded volume without filling the real disk.
var l2AvailableBytes = func(dir string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

type fsReservation struct{ held int64 }

type l2ReservationLedger struct {
	mu   sync.Mutex
	byFS map[string]*fsReservation
}

var l2Reservations = l2ReservationLedger{byFS: make(map[string]*fsReservation)}

// reserveL2Install claims size + mux headroom on the filesystem holding dir.
// The returned release function is idempotent and MUST be called on every exit
// path, including a failed rename.
func reserveL2Install(dir string, size int64) (func(), error) {
	if size < 0 {
		return nil, fmt.Errorf("L2 reservation: negative size %d", size)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	free, err := l2AvailableBytes(abs)
	if err != nil {
		return nil, fmt.Errorf("L2 reservation: statfs %s: %w", abs, err)
	}
	l2Reservations.mu.Lock()
	defer l2Reservations.mu.Unlock()
	fs := l2Reservations.byFS[abs]
	if fs == nil {
		fs = &fsReservation{}
		l2Reservations.byFS[abs] = fs
	}
	need := size + MuxHeadroomBytes
	if fs.held+need > free {
		return nil, fmt.Errorf("L2 reservation: %s has %d free bytes, need %d (install %d + mux headroom %d, already reserved %d)",
			abs, free, need, size, MuxHeadroomBytes, fs.held)
	}
	fs.held += need
	released := false
	var once sync.Once
	return func() {
		once.Do(func() {
			if released {
				return
			}
			released = true
			l2Reservations.mu.Lock()
			fs.held -= need
			if fs.held <= 0 {
				delete(l2Reservations.byFS, abs)
			}
			l2Reservations.mu.Unlock()
		})
	}, nil
}
