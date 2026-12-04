// Command artifact-keys exports the object-store content addresses the queue
// ledger still references.
//
// Object-store garbage collection is reference-driven: the store cannot know
// which of its immutable objects a job row still owns. This command answers
// that question from the only authority — the PostgreSQL ledger — and writes a
// file the objectstore's `-gc -referenced` pass reads. It is read-only: it
// never marks or deletes a row.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/migrate"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// ExportStats records what the export saw. SkippedNonCanonical counts ledger
// values that cannot name an object-store address (an older artifact naming
// scheme, a Drive URL); they are reported on stderr instead of being written,
// because a non-canonical line would make the GC reference file invalid.
type ExportStats struct {
	Referenced          int
	SkippedNonCanonical int
}

func main() {
	dbURL := flag.String("db-url", "", "PostgreSQL DSN (defaults to $DATABASE_URL)")
	out := flag.String("out", "-", "output file, or - for stdout")
	applyMigrations := flag.Bool("migrate", false, "apply pending migrations before exporting")
	timeout := flag.Duration("timeout", 2*time.Minute, "export timeout")
	flag.Parse()

	dsn := strings.TrimSpace(*dbURL)
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if dsn == "" {
		log.Fatal("artifact-keys: -db-url or $DATABASE_URL is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatalf("artifact-keys: open database: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("artifact-keys: connect database: %v", err)
	}
	if *applyMigrations {
		if err := migrate.Apply(ctx, db); err != nil {
			log.Fatalf("artifact-keys: apply migrations: %v", err)
		}
	}

	var stats ExportStats
	if *out == "-" {
		stats, err = exportReferencedKeys(ctx, db, os.Stdout)
	} else {
		stats, err = exportReferencedKeysToFile(ctx, db, *out)
	}
	if err != nil {
		log.Fatalf("artifact-keys: export: %v", err)
	}
	log.Printf("artifact-keys: referenced=%d skipped_non_canonical=%d out=%s", stats.Referenced, stats.SkippedNonCanonical, *out)
}

// exportReferencedKeysToFile writes the export atomically and keeps the
// previous generation next to it. The objectstore's retention gate stats the
// file's modification time, so a half-written export must never be visible: a
// reader either sees the previous complete set or the new one.
func exportReferencedKeysToFile(ctx context.Context, db *sql.DB, path string) (ExportStats, error) {
	var stats ExportStats
	err := writeExportFileAtomic(path, func(w io.Writer) error {
		var exportErr error
		stats, exportErr = exportReferencedKeys(ctx, db, w)
		return exportErr
	})
	return stats, err
}

// writeExportFileAtomic renders into a temporary file in the destination
// directory, fsyncs it, preserves the current export as <path>.prev, and only
// then renames the temporary file over the destination. A render failure leaves
// the previous export untouched and removes the temporary file.
func writeExportFileAtomic(path string, render func(io.Writer) error) error {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary export: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := render(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temporary export %s: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary export %s: %w", tmpPath, err)
	}

	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		if err := copyFileSynced(path, path+".prev"); err != nil {
			return fmt.Errorf("preserve previous export %s: %w", path, err)
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("install export %s: %w", path, err)
	}
	committed = true
	return nil
}

// copyFileSynced writes a durable copy of a small file: the previous export
// must be on disk before the rename replaces it.
func copyFileSynced(source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	return errors.Join(copyErr, syncErr, closeErr)
}

// exportReferencedKeys writes one canonical content address per line. Both the
// artifact address and the raw-timing-sidecar address are part of the ledger:
// a GC that only protected the clip would delete the sidecar it points at.
func exportReferencedKeys(ctx context.Context, db *sql.DB, out io.Writer) (ExportStats, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT storage_key FROM render_artifacts
		 WHERE storage_key IS NOT NULL AND btrim(storage_key) <> ''
		UNION
		SELECT chronon_timing_storage_key FROM render_artifacts
		 WHERE chronon_timing_storage_key IS NOT NULL AND btrim(chronon_timing_storage_key) <> ''
		ORDER BY 1`)
	if err != nil {
		return ExportStats{}, err
	}
	defer rows.Close()

	var keys []string
	stats := ExportStats{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return ExportStats{}, err
		}
		key = strings.TrimSpace(key)
		if !isContentAddress(key) {
			stats.SkippedNonCanonical++
			log.Printf("artifact-keys: WARN skipping non-canonical ledger key %q", key)
			continue
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return ExportStats{}, err
	}
	sort.Strings(keys)

	writer := tabwriter.NewWriter(out, 0, 8, 1, ' ', 0)
	fmt.Fprintf(writer, "# render_artifacts.storage_key + chronon_timing_storage_key\n")
	fmt.Fprintf(writer, "# generated by queue/cmd/artifact-keys; one sha256 content address per line\n")
	for _, key := range keys {
		fmt.Fprintln(writer, key)
	}
	if err := writer.Flush(); err != nil {
		return ExportStats{}, err
	}
	stats.Referenced = len(keys)
	return stats, nil
}

func isContentAddress(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
