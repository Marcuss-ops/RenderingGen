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

	"github.com/Marcuss-ops/RenderingGen/contentaddress"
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

// defaultScope is the reference set the CLI exports when -scope is omitted.
// The wide set is the only safe default: the object store is shared by the
// render pipeline, the media catalog and the localized-render reuse cache, so
// a narrow export would let the retention sweeper delete an object another
// table still owns. The narrow set remains available for diagnostics only.
const defaultScope = "ledger"

func main() {
	dbURL := flag.String("db-url", "", "PostgreSQL DSN (defaults to $DATABASE_URL)")
	out := flag.String("out", "-", "output file, or - for stdout")
	applyMigrations := flag.Bool("migrate", false, "apply pending migrations before exporting")
	scope := flag.String("scope", defaultScope,
		"which addresses to export: ledger (every ledger table that can name a stored object) or renderinggen (render_artifacts only; diagnostic, never use for retention)")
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

	exporter := exportLedgerReferences
	switch strings.ToLower(strings.TrimSpace(*scope)) {
	case "", "ledger":
	case "renderinggen":
		exporter = exportReferencedKeys
	default:
		log.Fatalf("artifact-keys: unknown -scope %q (want ledger or renderinggen)", *scope)
	}

	var stats ExportStats
	if *out == "-" {
		stats, err = exporter(ctx, db, os.Stdout)
	} else {
		stats, err = exporterToFile(ctx, db, exporter, *out)
	}
	if err != nil {
		log.Fatalf("artifact-keys: export: %v", err)
	}
	log.Printf("artifact-keys: scope=%s referenced=%d skipped_non_canonical=%d out=%s", *scope, stats.Referenced, stats.SkippedNonCanonical, *out)
}

// exportReferencedKeysToFile writes the export atomically and keeps the
// previous generation next to it. The objectstore's retention gate stats the
// file's modification time, so a half-written export must never be visible: a
// reader either sees the previous complete set or the new one.
func exporterToFile(ctx context.Context, db *sql.DB, exporter func(context.Context, *sql.DB, io.Writer) (ExportStats, error), path string) (ExportStats, error) {
	var stats ExportStats
	err := writeExportFileAtomic(path, func(w io.Writer) error {
		var exportErr error
		stats, exportErr = exporter(ctx, db, w)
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

// referenceColumn is one ledger column that can name a stored object. The list
// below is the single declaration of the reference set; the SQL is a
// projection of it. Queue-owned columns are checked against the embedded
// migrations by TestReferenceColumnsMatchMigrations; the PipelineGen-owned
// columns are an explicit cross-service contract (that schema is not embedded
// here), not a second copy of a queue fact.
type referenceColumn struct {
	Table  string
	Column string
	Owner  string
}

// renderArtifactReferenceColumns is the narrow, diagnostic view: only the
// render artifacts the queue published. It is not the retention contract.
var renderArtifactReferenceColumns = []referenceColumn{
	{Table: "render_artifacts", Column: "storage_key", Owner: "queue"},
	{Table: "render_artifacts", Column: "chronon_timing_storage_key", Owner: "queue"},
}

// ledgerReferenceColumns is the wide reference set: every ledger column that
// can name a stored object. The object store is shared by the render pipeline,
// the media catalog and the localized-render reuse cache, so a reference set
// that only read render_artifacts would let the retention sweeper delete an
// entity image, a source asset or a reuse record that another table still owns
// (measured 2026-12-05: 593 of 3158 stored objects were covered by the narrow
// set, 836 by this one). Over-inclusion only keeps bytes longer; it never
// deletes a referenced object.
var ledgerReferenceColumns = []referenceColumn{
	{Table: "render_artifacts", Column: "storage_key", Owner: "queue"},
	{Table: "render_artifacts", Column: "chronon_timing_storage_key", Owner: "queue"},
	{Table: "render_artifacts", Column: "chronon_timing_sha256", Owner: "queue"},
	{Table: "render_artifacts", Column: "sha256", Owner: "queue"},
	{Table: "clip_render_cache", Column: "storage_key", Owner: "pipelinegen"},
	{Table: "localized_render_reuse", Column: "storage_key", Owner: "pipelinegen"},
	{Table: "media_assets", Column: "content_sha256", Owner: "pipelinegen"},
	{Table: "media_assets", Column: "binary_sha256", Owner: "pipelinegen"},
	{Table: "media_asset_sources", Column: "content_sha256", Owner: "pipelinegen"},
	{Table: "asset_versions", Column: "content_sha256", Owner: "pipelinegen"},
	{Table: "asset_locations", Column: "content_sha256", Owner: "pipelinegen"},
	{Table: "registry_events", Column: "after_hash", Owner: "pipelinegen"},
	{Table: "asset_text_tracks", Column: "text_hash", Owner: "pipelinegen"},
	{Table: "asset_text_tracks", Column: "source_text_hash", Owner: "pipelinegen"},
}

// buildReferenceQuery projects the column list onto one ordered UNION. The
// table and column names are package constants, never user input.
func buildReferenceQuery(columns []referenceColumn) string {
	var b strings.Builder
	for i, c := range columns {
		if i > 0 {
			b.WriteString("\n\t\tUNION")
		}
		fmt.Fprintf(&b, "\n\t\tSELECT %s FROM %s\n\t\t WHERE %s IS NOT NULL AND btrim(%s) <> ''", c.Column, c.Table, c.Column, c.Column)
	}
	b.WriteString("\n\t\tORDER BY 1")
	return b.String()
}

var renderArtifactReferenceQuery = buildReferenceQuery(renderArtifactReferenceColumns)
var ledgerReferenceQuery = buildReferenceQuery(ledgerReferenceColumns)

func exportReferencedKeys(ctx context.Context, db *sql.DB, out io.Writer) (ExportStats, error) {
	return exportKeys(ctx, db, renderArtifactReferenceQuery,
		"# render_artifacts.storage_key + chronon_timing_storage_key", out)
}

func exportLedgerReferences(ctx context.Context, db *sql.DB, out io.Writer) (ExportStats, error) {
	return exportKeys(ctx, db, ledgerReferenceQuery,
		"# all ledger content addresses (render_artifacts, media catalog, render caches, registry, text tracks)", out)
}

func exportKeys(ctx context.Context, db *sql.DB, query, header string, out io.Writer) (ExportStats, error) {
	rows, err := db.QueryContext(ctx, query)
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
	fmt.Fprintf(writer, "%s\n", header)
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
	return contentaddress.IsCanonical(value)
}
