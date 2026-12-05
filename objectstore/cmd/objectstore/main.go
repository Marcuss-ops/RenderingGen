// Command objectstore runs the central object store (L3 artifact storage).
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Marcuss-ops/RenderingGen/objectstore/internal/buildinfo"
	"github.com/Marcuss-ops/RenderingGen/objectstore/internal/server"
	"github.com/Marcuss-ops/RenderingGen/objectstore/internal/store"
)

// publicReadMiddleware permits time-limited, content-addressed GETs for
// workers. Uploads, staging, health and HEAD still require the private bearer
// token. The signature is HMAC-SHA256("GET\\n/<path>\\n<expires>") so the
// URL grants access to exactly one immutable object and method.
func publicReadMiddleware(token, signingSecret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if token != "" && len(auth) > len(prefix) && strings.HasPrefix(auth, prefix) &&
			subtle.ConstantTimeCompare([]byte(auth[len(prefix):]), []byte(token)) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/objects/") && signingSecret != "" {
			expiresRaw := r.URL.Query().Get("expires")
			expires, err := strconv.ParseInt(expiresRaw, 10, 64)
			sig, decodeErr := hex.DecodeString(r.URL.Query().Get("sig"))
			if err == nil && decodeErr == nil && expires >= time.Now().Unix() && expires <= time.Now().Add(30*24*time.Hour).Unix() {
				message := fmt.Sprintf("GET\n%s\n%d", r.URL.Path, expires)
				mac := hmac.New(sha256.New, []byte(signingSecret))
				_, _ = mac.Write([]byte(message))
				if hmac.Equal(sig, mac.Sum(nil)) {
					next.ServeHTTP(w, r)
					return
				}
			}
			http.Error(w, "invalid or expired signed object URL", http.StatusUnauthorized)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

// parseByteSize accepts a plain byte count or a KiB/MiB/GiB/TiB suffix (KB/MB/GB/TB
// accepted as powers of 1024, matching how the operator sizes a volume).
func parseByteSize(raw string) (int64, error) {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" {
		return 0, nil
	}
	units := []struct {
		suffix string
		factor int64
	}{
		{"TIB", 1 << 40}, {"TB", 1 << 40},
		{"GIB", 1 << 30}, {"GB", 1 << 30},
		{"MIB", 1 << 20}, {"MB", 1 << 20},
		{"KIB", 1 << 10}, {"KB", 1 << 10},
		{"B", 1},
	}
	factor := int64(1)
	for _, unit := range units {
		if strings.HasSuffix(upper, unit.suffix) {
			factor = unit.factor
			upper = strings.TrimSpace(strings.TrimSuffix(upper, unit.suffix))
			break
		}
	}
	value, err := strconv.ParseFloat(upper, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	return int64(value * float64(factor)), nil
}

// startRetentionSweeper runs the automatic TTL + LRU cap pass. It is opt-in:
// with neither OBJECTSTORE_MAX_AGE nor OBJECTSTORE_MAX_BYTES configured the
// store keeps its historical keep-forever behaviour, so a developer volume is
// never emptied by an unnoticed default.
func startRetentionSweeper(ctx context.Context, st *store.Store) {
	maxAgeRaw := strings.TrimSpace(os.Getenv("OBJECTSTORE_MAX_AGE"))
	maxBytesRaw := strings.TrimSpace(os.Getenv("OBJECTSTORE_MAX_BYTES"))
	if maxAgeRaw == "" && maxBytesRaw == "" {
		log.Printf("object store retention: disabled (set OBJECTSTORE_MAX_AGE and/or OBJECTSTORE_MAX_BYTES)")
		return
	}
	interval := 15 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("OBJECTSTORE_SWEEP_INTERVAL")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			log.Fatalf("OBJECTSTORE_SWEEP_INTERVAL must be a positive duration, got %q", raw)
		}
		interval = parsed
	}
	var maxAge time.Duration
	if maxAgeRaw != "" {
		parsed, err := time.ParseDuration(maxAgeRaw)
		if err != nil || parsed <= 0 {
			log.Fatalf("OBJECTSTORE_MAX_AGE must be a positive duration, got %q", maxAgeRaw)
		}
		maxAge = parsed
	}
	maxBytes, err := parseByteSize(maxBytesRaw)
	if err != nil {
		log.Fatalf("OBJECTSTORE_MAX_BYTES: %v", err)
	}
	protection := time.Hour
	if raw := strings.TrimSpace(os.Getenv("OBJECTSTORE_SWEEP_PROTECT_AGE")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed < 0 {
			log.Fatalf("OBJECTSTORE_SWEEP_PROTECT_AGE must be a duration, got %q", raw)
		}
		protection = parsed
	}
	// Freshness gate. The export is a snapshot: rows written after it name
	// addresses it cannot protect, and an age/LRU pass classifies those bytes
	// as orphans. The safe window is the shortest one that makes a deletion
	// possible at all - ProtectAge for the cap, MaxAge for the age bound - so
	// the default is the tighter of the two and every pass refuses a stale
	// export instead of deleting on it.
	referenceMaxAge := protection
	if referenceMaxAge <= 0 {
		referenceMaxAge = time.Hour
	}
	if maxAge > 0 && maxAge < referenceMaxAge {
		referenceMaxAge = maxAge
	}
	if raw := strings.TrimSpace(os.Getenv("OBJECTSTORE_REFERENCED_MAX_AGE")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			log.Fatalf("OBJECTSTORE_REFERENCED_MAX_AGE must be a positive duration, got %q", raw)
		}
		referenceMaxAge = parsed
	}
	// Pinned content addresses survive every pass. They are the shared assets
	// a TTL cannot understand: the canonical Inter/Inter-Bold fonts are reused
	// across jobs, can sit untouched longer than MAX AGE, and their loss fails
	// every later render that needs them. An invalid address is fatal at
	// startup, not silently ignored.
	pinned, err := loadPinnedKeys()
	if err != nil {
		log.Fatalf("object store retention: %v", err)
	}
	// A TTL/LRU pass may only remove bytes the queue ledger does not own. The
	// export is the same file the reference-driven GC consumes; without it the
	// safe answer is "do not delete", so startup fails instead of guessing.
	referencedPath := strings.TrimSpace(os.Getenv("OBJECTSTORE_REFERENCED"))
	if referencedPath == "" {
		log.Fatalf("object store retention: OBJECTSTORE_REFERENCED is required when MAX_AGE or MAX_BYTES is set (export the queue ledger first)")
	}
	log.Printf("object store retention: interval=%s max_age=%s max_bytes=%d protect_age=%s pinned=%d referenced=%s referenced_max_age=%s",
		interval, maxAge, maxBytes, protection, len(pinned), referencedPath, referenceMaxAge)
	if age, err := store.ReferenceAge(referencedPath, time.Now()); err == nil {
		log.Printf("object store retention: referenced_export=%s referenced_export_age_seconds=%d", referencedPath, int64(age.Seconds()))
	} else {
		log.Printf("object store retention: referenced_export=%s referenced_export_age_seconds=unknown err=%v", referencedPath, err)
	}
	sweep := func() {
		modTime, statErr := store.ReferenceModTime(referencedPath)
		ageField := "unknown"
		if statErr == nil {
			age := time.Since(modTime)
			if age < 0 {
				age = 0
			}
			ageField = strconv.FormatInt(int64(age.Seconds()), 10)
		}
		referenced, err := store.LoadReferencedKeys(referencedPath)
		if err != nil {
			log.Printf("object store retention skipped: reference set unavailable: %v referenced_export=%s referenced_export_age_seconds=%s", err, referencedPath, ageField)
			return
		}
		report, err := st.Sweep(store.SweepOptions{
			MaxAge: maxAge, MaxBytes: maxBytes, ProtectAge: protection, Pinned: pinned, Referenced: referenced,
			ReferencedModTime: modTime, MaxReferenceAge: referenceMaxAge,
		})
		if errors.Is(err, store.ErrStaleReferenceSet) {
			log.Printf("object store retention refused: %v referenced_export=%s referenced_export_age_seconds=%s", err, referencedPath, ageField)
			return
		}
		if err != nil {
			log.Printf("object store retention sweep: %v referenced_export=%s referenced_export_age_seconds=%s", err, referencedPath, ageField)
			return
		}
		log.Printf("object store retention sweep: scanned=%d expired=%d lru=%d staging=%d kept_pinned=%d kept_referenced=%d freed_bytes=%d bytes_after=%d referenced_export=%s referenced_export_age_seconds=%s",
			report.Scanned, report.DeletedAge, report.DeletedCap, report.DeletedStale, report.KeptPinned, report.KeptReferenced, report.FreedBytes, report.BytesAfter, referencedPath, ageField)
	}
	sweep()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// loadPinnedKeys combines OBJECTSTORE_PINNED_KEYS (comma/whitespace
// separated) with OBJECTSTORE_PINNED_FILE (one address per line, so the list
// can live in the deployment's asset manifest and be reviewed like code).
func loadPinnedKeys() (map[string]struct{}, error) {
	raw := strings.TrimSpace(os.Getenv("OBJECTSTORE_PINNED_KEYS"))
	if path := strings.TrimSpace(os.Getenv("OBJECTSTORE_PINNED_FILE")); path != "" {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read OBJECTSTORE_PINNED_FILE: %w", err)
		}
		raw += "\n" + string(content)
	}
	return store.ParsePinnedKeys(raw)
}

func gcMode(del bool) string {
	if del {
		return "delete"
	}
	return "dry-run"
}

func main() {
	defaultAddr := os.Getenv("OBJECTSTORE_ADDR")
	if defaultAddr == "" {
		defaultAddr = ":9000"
	}
	addr := flag.String("addr", defaultAddr, "listen address")
	dataDir := flag.String("data-dir", "/var/lib/objectstore", "data directory")
	verifyAll := flag.Bool("verify-all", false,
		"verify every stored object against its content address, report staging leftovers, and exit non-zero on any violation (read-only; does not serve)")
	collectGarbage := flag.Bool("gc", false,
		"report objects not referenced by -referenced (dry run unless -delete is set; does not serve)")
	referencedKeys := flag.String("referenced", "",
		"with -gc: file listing the content addresses the queue ledger still references, one per line")
	gcDelete := flag.Bool("delete", false,
		"with -gc: actually delete unreferenced objects older than -min-age (without it the pass is a dry run)")
	gcMinAge := flag.Duration("min-age", 24*time.Hour,
		"with -gc -delete: only delete objects unreferenced and untouched for at least this long")
	referencedMaxAge := flag.Duration("referenced-max-age", 0,
		"with -gc: refuse to run when the -referenced export is older than this (0 uses -min-age; required with -min-age 0)")
	flag.Parse()

	// Publish the process identity before anything can fail, so /health answers
	// "which object store binary, which commit, which store contract is this?"
	// The store is the third service in the render path and the last one to be
	// able to identify itself; without it an operator can read the revision of
	// the PipelineGen server and the RenderingGen worker but has to guess which
	// build is behind :9000.
	//
	// There is no config FILE for this service (it is configured entirely by
	// flags and environment), so config_path stays empty rather than being
	// pointed at something that is not a config — absence is reported, never
	// fabricated.
	workerID, hostErr := os.Hostname()
	if hostErr != nil {
		workerID = "unknown"
	}
	buildinfo.SetRuntime(buildinfo.RuntimeInfo{Mode: "objectstore", WorkerID: workerID})

	st := store.New(*dataDir)

	// Operator integrity audit. The write path proves that objects THIS
	// process accepted hash to their address; it says nothing about a store
	// directory restored from a backup, synced from another host or copied by
	// hand. This is the check an operator runs after such an operation, and
	// the reason it is read-only is that a check which repairs what it finds
	// cannot be used as evidence.
	if *verifyAll {
		report, err := st.Scan()
		if err != nil {
			log.Fatalf("integrity scan failed: %v", err)
		}
		log.Printf("integrity scan: data-dir=%s objects=%d verified=%d violations=%d staging=%d",
			*dataDir, report.Objects, report.Verified, len(report.Failures), len(report.Staging))
		for _, failure := range report.Failures {
			log.Printf("INTEGRITY VIOLATION key=%s path=%s reason=%s", failure.Key, failure.Path, failure.Reason)
		}
		for _, path := range report.Staging {
			log.Printf("STAGING LEFTOVER path=%s", path)
		}
		if !report.Clean() {
			log.Fatalf("integrity scan found %d violation(s) and %d staging leftover(s): the store is holding bytes that do not match their addresses",
				len(report.Failures), len(report.Staging))
		}
		return
	}
	// Orphan collection. The queue owns the ledger, so it exports the
	// referenced addresses; this process only answers "which stored bytes are
	// not in that set?". The dry run is the default because deleting a CAS
	// object is irreversible and a published artifact can still be referenced
	// by a job whose row was written after the export.
	if *collectGarbage {
		if strings.TrimSpace(*referencedKeys) == "" {
			log.Fatal("objectstore gc: -referenced <file> is required; collect without the ledger would delete every object")
		}
		// The export is only a claim about the ledger at the moment it was
		// written. The safe maximum age is the same window that makes an
		// object eligible at all: a row written after the export can only own
		// an object younger than the window, and such an object is protected.
		freshness := *referencedMaxAge
		if freshness <= 0 {
			if *gcMinAge <= 0 {
				log.Fatal("objectstore gc: -min-age 0 requires an explicit -referenced-max-age; without an age window a stale export is indistinguishable from a fresh one")
			}
			freshness = *gcMinAge
		}
		referenced, err := store.LoadReferencedKeys(*referencedKeys)
		if err != nil {
			log.Fatalf("objectstore gc: read referenced keys: %v", err)
		}
		// The one-shot collector shares the pinned contract with the
		// automatic sweep. Without this set a `-gc -delete` would remove a
		// shared asset (the canonical fonts) that no ledger row names.
		pinned, err := loadPinnedKeys()
		if err != nil {
			log.Fatalf("objectstore gc: %v", err)
		}
		modTime, err := store.ReferenceModTime(*referencedKeys)
		if err != nil {
			log.Fatalf("objectstore gc: stat referenced keys: %v", err)
		}
		report, err := st.CollectGarbage(store.GCOptions{
			Referenced:        referenced,
			Pinned:            pinned,
			Delete:            *gcDelete,
			MinAge:            *gcMinAge,
			ReferencedModTime: modTime,
			MaxReferenceAge:   freshness,
		})
		if errors.Is(err, store.ErrStaleReferenceSet) {
			log.Fatalf("objectstore gc: %v: refresh the export (queue/cmd/artifact-keys) before collecting", err)
		}
		if err != nil {
			log.Fatalf("objectstore gc: %v", err)
		}
		referenceAge := time.Since(modTime)
		if referenceAge < 0 {
			referenceAge = 0
		}
		log.Printf("gc scan: data-dir=%s mode=%s referenced=%d pinned=%d referenced-age=%s referenced-max-age=%s scanned=%d kept-pinned=%d kept-young=%d orphans=%d orphan-bytes=%d staging=%d deleted=%d deleted-bytes=%d",
			*dataDir, gcMode(*gcDelete), len(referenced), len(pinned), referenceAge.Round(time.Second), freshness, report.Scanned, report.KeptPinned, report.KeptYoung,
			len(report.Orphans), report.OrphanBytes, len(report.Staging), report.Deleted, report.DeletedSize)
		for _, orphan := range report.Orphans {
			log.Printf("GC ORPHAN key=%s path=%s bytes=%d modified=%s reason=%s",
				orphan.Key, orphan.Path, orphan.SizeBytes, orphan.ModTime.UTC().Format(time.RFC3339), orphan.Reason)
		}
		for _, staging := range report.Staging {
			log.Printf("GC STAGING path=%s bytes=%d modified=%s", staging.Path, staging.SizeBytes, staging.ModTime.UTC().Format(time.RFC3339))
		}
		return
	}
	srv := server.New(st)
	srv.SetBuildInfo(buildinfo.Current)
	var handler http.Handler = srv.Handler()
	token := os.Getenv("OBJECTSTORE_TOKEN")
	signingSecret := os.Getenv("OBJECTSTORE_SIGNING_SECRET")
	if signingSecret != "" && len(signingSecret) < 32 {
		log.Fatal("OBJECTSTORE_SIGNING_SECRET must contain at least 32 characters")
	}
	if signingSecret != "" && token == "" {
		log.Fatal("OBJECTSTORE_TOKEN is required when signed public reads are enabled")
	}
	if token != "" || signingSecret != "" {
		handler = publicReadMiddleware(token, signingSecret, handler)
		if token != "" {
			log.Printf("object store private API auth: enabled (OBJECTSTORE_TOKEN)")
		} else {
			log.Printf("object store private API auth: disabled (set OBJECTSTORE_TOKEN)")
		}
		if signingSecret != "" {
			log.Printf("object store signed public GET: enabled (OBJECTSTORE_SIGNING_SECRET)")
		} else {
			log.Printf("object store signed public GET: disabled (set OBJECTSTORE_SIGNING_SECRET)")
		}
	} else {
		log.Printf("object store auth: disabled (local/dev posture)")
	}
	var secureServer *http.Server
	var secureListener net.Listener
	if tlsAddr := strings.TrimSpace(os.Getenv("OBJECTSTORE_TLS_ADDR")); tlsAddr != "" {
		certFile := strings.TrimSpace(os.Getenv("OBJECTSTORE_TLS_CERT_FILE"))
		keyFile := strings.TrimSpace(os.Getenv("OBJECTSTORE_TLS_KEY_FILE"))
		if certFile == "" || keyFile == "" {
			log.Fatal("OBJECTSTORE_TLS_ADDR requires OBJECTSTORE_TLS_CERT_FILE and OBJECTSTORE_TLS_KEY_FILE")
		}
		certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			log.Fatalf("load object store TLS certificate: %v", err)
		}
		secureListener, err = net.Listen("tcp", tlsAddr)
		if err != nil {
			log.Fatalf("listen for object store HTTPS on %s: %v", tlsAddr, err)
		}
		secureServer = &http.Server{
			Addr: tlsAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 10 * time.Minute, WriteTimeout: 10 * time.Minute, IdleTimeout: 120 * time.Second,
			TLSConfig: &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		}
		go func() {
			log.Printf("object store HTTPS listening on %s", tlsAddr)
			if err := secureServer.Serve(tls.NewListener(secureListener, secureServer.TLSConfig)); err != nil && err != http.ErrServerClosed {
				log.Printf("object store HTTPS listener: %v", err)
			}
		}()
	}

	shutdownTimeout := 25 * time.Second
	if v := strings.TrimSpace(os.Getenv("OBJECTSTORE_SHUTDOWN_TIMEOUT")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			shutdownTimeout = d
		}
	}
	log.Printf("object store listening on %s (data-dir=%s)", *addr, *dataDir)
	server := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Minute,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startRetentionSweeper(ctx, st)
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		log.Printf("object store shutting down: draining in-flight PUT/GET")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if secureServer != nil {
			if err := secureServer.Shutdown(shutdownCtx); err != nil {
				log.Fatalf("object store HTTPS shutdown: %v", err)
			}
		}
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Fatalf("object store shutdown: %v", err)
		}
		if err := <-errCh; err != nil && err != http.ErrServerClosed {
			log.Fatalf("object store: %v", err)
		}
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}
}
