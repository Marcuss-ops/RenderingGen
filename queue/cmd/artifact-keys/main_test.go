package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/migrate"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/testsupport"
)

// TestWriteExportFileAtomicInstallsNewAndPreservesPrevious is the timer's
// writing contract: the objectstore stats this file's mtime, so a reader must
// never see a half-written export, and the previous generation stays available
// for recovery.
func TestWriteExportFileAtomicInstallsNewAndPreservesPrevious(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "referenced-keys.txt")
	if err := os.WriteFile(out, []byte("old-export\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeExportFileAtomic(out, func(w io.Writer) error {
		_, err := io.WriteString(w, "new-export\n")
		return err
	}); err != nil {
		t.Fatalf("writeExportFileAtomic: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-export\n" {
		t.Fatalf("export = %q, want the new content", got)
	}
	previous, err := os.ReadFile(out + ".prev")
	if err != nil {
		t.Fatalf("previous export: %v", err)
	}
	if string(previous) != "old-export\n" {
		t.Fatalf("previous export = %q, want the old content", previous)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("temporary export left behind: %s", entry.Name())
		}
	}
}

// TestWriteExportFileAtomicKeepsPreviousOnFailure is the fail-safe half: a
// failed export (database error, timeout) must leave the current reference set
// untouched, because the retention gate still reads it.
func TestWriteExportFileAtomicKeepsPreviousOnFailure(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "referenced-keys.txt")
	if err := os.WriteFile(out, []byte("old-export\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeExportFileAtomic(out, func(w io.Writer) error {
		_, _ = io.WriteString(w, "partial\n")
		return errors.New("database went away")
	}); err == nil {
		t.Fatal("writeExportFileAtomic accepted a failed render")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old-export\n" {
		t.Fatalf("export = %q, want the old content preserved", got)
	}
	if _, err := os.Stat(out + ".prev"); !os.IsNotExist(err) {
		t.Fatalf("a failed export must not rewrite the previous generation: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("directory = %v, want only the untouched export", entries)
	}
}

// TestWriteExportFileAtomicFirstRun has no previous generation to keep: the
// rename still installs the export and no .prev is fabricated.
func TestWriteExportFileAtomicFirstRun(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "referenced-keys.txt")
	if err := writeExportFileAtomic(out, func(w io.Writer) error {
		_, err := io.WriteString(w, "first\n")
		return err
	}); err != nil {
		t.Fatalf("writeExportFileAtomic: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("export missing: %v", err)
	}
	if _, err := os.Stat(out + ".prev"); !os.IsNotExist(err) {
		t.Fatalf("first run must not create a previous export: %v", err)
	}
}

// TestExportReferencedKeysIncludesArtifactAndTimingSidecar runs against the
// real PostgreSQL schema: the artifact address and its raw-timing sidecar are
// two separate ledger columns, and a GC that protected only the clip would
// delete the sidecar it still points at.
func TestExportReferencedKeysIncludesArtifactAndTimingSidecar(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("RENDERINGGEN_REQUIRE_POSTGRES_TESTS") == "1" {
			t.Fatal("TEST_DATABASE_URL is unset while RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1")
		}
		t.Skip("TEST_DATABASE_URL not set; skipping artifact key export test")
	}
	testsupport.RequireDedicatedTestDatabase(t, dsn)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := migrate.Apply(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	testsupport.SerializeDBTest(t, db)
	if _, err := db.ExecContext(ctx, `TRUNCATE render_jobs CASCADE`); err != nil {
		t.Fatal(err)
	}

	clip := strings.Repeat("a", 64)
	sidecar := strings.Repeat("b", 64)
	if _, err := db.ExecContext(ctx,
		`INSERT INTO render_jobs (id, job_type, state) VALUES ('job-export', 'render_segment', 'completed')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO render_artifacts (id, job_id, kind, storage_key, chronon_timing_storage_key)
		VALUES ('art-export', 'job-export', 'overlay', $1, $2)`, clip, sidecar); err != nil {
		t.Fatal(err)
	}
	// A legacy artifact naming scheme cannot address an object-store file; the
	// export warns and skips it instead of emitting an invalid reference line.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO render_artifacts (id, job_id, kind, storage_key)
		VALUES ('art-legacy', 'job-export', 'overlay', 'overlay/job-export/out.mp4')`); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	stats, err := exportReferencedKeys(ctx, db, &out)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if stats.Referenced != 2 || stats.SkippedNonCanonical != 1 {
		t.Fatalf("stats = %+v, want 2 referenced / 1 skipped", stats)
	}

	got := map[string]bool{}
	for _, line := range strings.Split(out.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		got[line] = true
	}
	if len(got) != 2 || !got[clip] || !got[sidecar] {
		t.Fatalf("exported keys = %v, want clip %s and sidecar %s", got, clip, sidecar)
	}
}

// TestExportLedgerReferencesIncludesMediaCatalog proves the wide scope protects
// the objects the media catalog owns, and that the narrow scope does not. The
// object store is shared: an entity image (media_assets), a source asset, a
// localized-render reuse record or a registry hash that another table still
// points at would look like garbage to the retention sweeper, which would then
// delete it once the TTL expired (measured 2026-12-05: 593 of 3158 stored
// objects were covered by render_artifacts alone, 836 by the wide scope).
func TestExportLedgerReferencesIncludesMediaCatalog(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		if os.Getenv("RENDERINGGEN_REQUIRE_POSTGRES_TESTS") == "1" {
			t.Fatal("TEST_DATABASE_URL is unset while RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1")
		}
		t.Skip("TEST_DATABASE_URL not set; skipping ledger reference export test")
	}
	testsupport.RequireDedicatedTestDatabase(t, dsn)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := migrate.Apply(ctx, db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	testsupport.SerializeDBTest(t, db)

	// The media catalog schema is owned by PipelineGen's migrations, not by the
	// queue's, so this test installs the columns the exporter reads. The subject
	// under test is the reference set, not the catalog's full DDL; each table
	// below mirrors the columns ledgerReferenceQuery selects. Nothing is dropped:
	// rows are keyed by a per-run suffix, so a test database that already holds
	// the real catalog is never modified structurally.
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS media_assets (id text PRIMARY KEY, content_sha256 text, binary_sha256 text)`,
		`CREATE TABLE IF NOT EXISTS media_asset_sources (source_id text PRIMARY KEY, asset_id text, content_sha256 text)`,
		`CREATE TABLE IF NOT EXISTS asset_versions (id bigserial PRIMARY KEY, asset_id text, version_number integer, content_sha256 text)`,
		`CREATE TABLE IF NOT EXISTS asset_locations (id bigserial PRIMARY KEY, asset_id text, location_kind text, content_sha256 text)`,
		`CREATE TABLE IF NOT EXISTS clip_render_cache (fingerprint text PRIMARY KEY, asset_id text, storage_key text, sha256 text, size_bytes bigint)`,
		`CREATE TABLE IF NOT EXISTS localized_render_reuse (fingerprint text PRIMARY KEY, local_path text, sha256 text, size_bytes bigint, duration_ms bigint, storage_key text)`,
		`CREATE TABLE IF NOT EXISTS asset_text_tracks (id bigserial PRIMARY KEY, asset_id text, language_code text, text_kind text, text_hash text, source_text_hash text)`,
		`CREATE TABLE IF NOT EXISTS registry_events (seq bigserial PRIMARY KEY, event_id text, event_type text, created_at text, after_hash text)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("prepare media catalog fixture (%s): %v", stmt, err)
		}
	}

	addr := func(c string) string { return strings.Repeat(c, 64) }
	run := strconv.FormatInt(time.Now().UnixNano(), 10)
	assetID := "asset-wide-" + run

	for _, fixture := range []struct {
		stmt string
		args []any
	}{
		{`INSERT INTO media_assets (id, content_sha256, binary_sha256) VALUES ($1, $2, $3)`,
			[]any{assetID, addr("1"), addr("2")}},
		{`INSERT INTO media_asset_sources (source_id, asset_id, content_sha256) VALUES ($1, $2, $3)`,
			[]any{"src-wide-" + run, assetID, addr("3")}},
		{`INSERT INTO asset_versions (asset_id, version_number, content_sha256) VALUES ($1, $2, $3)`,
			[]any{assetID, 1, addr("4")}},
		{`INSERT INTO asset_locations (asset_id, location_kind, content_sha256) VALUES ($1, $2, $3)`,
			[]any{assetID, "local", addr("5")}},
		{`INSERT INTO clip_render_cache (fingerprint, asset_id, storage_key, sha256, size_bytes) VALUES ($1, $2, $3, $4, $5)`,
			[]any{"fp-clip-" + run, assetID, addr("6"), addr("a"), 1024}},
		{`INSERT INTO localized_render_reuse (fingerprint, local_path, sha256, size_bytes, duration_ms, storage_key) VALUES ($1, $2, $3, $4, $5, $6)`,
			[]any{"fp-loc-" + run, "/tmp/reuse.mp4", addr("b"), 2048, 1000, addr("7")}},
		{`INSERT INTO asset_text_tracks (asset_id, language_code, text_kind, text_hash, source_text_hash) VALUES ($1, $2, $3, $4, $5)`,
			[]any{assetID, "it", "transcript", addr("8"), addr("c")}},
		{`INSERT INTO registry_events (event_id, event_type, created_at, after_hash) VALUES ($1, $2, $3, $4)`,
			[]any{"evt-wide-" + run, "asset.updated", "2026-12-05T00:00:00Z", addr("9")}},
	} {
		if _, err := db.ExecContext(ctx, fixture.stmt, fixture.args...); err != nil {
			t.Fatalf("insert catalog fixture: %v", err)
		}
	}

	// Each address lives in exactly one catalog column, so a failure names the
	// table whose object the retention sweeper would delete.
	wants := []struct{ column, key string }{
		{"media_assets.content_sha256", addr("1")},
		{"media_assets.binary_sha256", addr("2")},
		{"media_asset_sources.content_sha256", addr("3")},
		{"asset_versions.content_sha256", addr("4")},
		{"asset_locations.content_sha256", addr("5")},
		{"clip_render_cache.storage_key", addr("6")},
		{"localized_render_reuse.storage_key", addr("7")},
		{"asset_text_tracks.text_hash", addr("8")},
		{"asset_text_tracks.source_text_hash", addr("c")},
		{"registry_events.after_hash", addr("9")},
	}

	var wide, narrow bytes.Buffer
	if _, err := exportLedgerReferences(ctx, db, &wide); err != nil {
		t.Fatalf("wide export: %v", err)
	}
	if _, err := exportReferencedKeys(ctx, db, &narrow); err != nil {
		t.Fatalf("narrow export: %v", err)
	}
	wideKeys := parseExportKeys(t, wide.String())
	narrowKeys := parseExportKeys(t, narrow.String())

	for _, f := range wants {
		if !wideKeys[f.key] {
			t.Errorf("wide export is missing %s (%s): the retention sweeper would delete it", f.key, f.column)
		}
		if narrowKeys[f.key] {
			t.Errorf("narrow export unexpectedly contains %s (%s): the fixture must only prove the wide scope", f.key, f.column)
		}
	}
}

// TestDefaultScopeIsLedger pins the CLI default that the retention gate relies
// on. The narrow scope is a diagnostic view of render_artifacts only; using it
// for an export that the object store consumes would classify every media,
// cache and text reference as garbage.
func TestDefaultScopeIsLedger(t *testing.T) {
	if defaultScope != "ledger" {
		t.Fatalf("defaultScope = %q, want %q: the retention export must default to the wide reference set", defaultScope, "ledger")
	}
}

// parseExportKeys returns the address lines of an export, ignoring headers and
// blank lines.
func parseExportKeys(t *testing.T, raw string) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		keys[line] = true
	}
	return keys
}
