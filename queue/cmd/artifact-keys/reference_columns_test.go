package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/queue/migrations"
)

var (
	createTableRE = regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*\((.*?)\)\s*;`)
	alterTableRE  = regexp.MustCompile(`(?is)ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s+(.*?);`)
	addColumnRE   = regexp.MustCompile(`(?is)ADD\s+COLUMN\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)`)
	columnLineRE  = regexp.MustCompile(`(?m)^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s+`)
)

// nonObjectHashColumns is the reviewed exception list for a column whose name
// looks like a content address but is not an object-store reference. It is
// deliberately empty: adding an entry is a decision, not a silent skip.
var nonObjectHashColumns = map[string]string{}

// TestReferenceColumnsMatchMigrations is the completeness gate for the
// queue-owned half of the reference set. The wide query used to be a hand-
// maintained list of 13 UNIONs; a migration adding a storage_key/sha256 column
// would silently leave it out, and the retention sweeper would delete the
// object. This test derives the columns from the embedded migrations and
// requires every reference-looking one to be declared in referenceColumns.
func TestReferenceColumnsMatchMigrations(t *testing.T) {
	declared := make(map[string]referenceColumn, len(ledgerReferenceColumns))
	for _, c := range ledgerReferenceColumns {
		if c.Owner != "queue" && c.Owner != "pipelinegen" {
			t.Fatalf("reference column %s.%s has owner %q, want queue or pipelinegen", c.Table, c.Column, c.Owner)
		}
		declared[strings.ToLower(c.Table+"."+c.Column)] = c
	}

	for _, found := range queueObjectReferenceColumns(t) {
		key := strings.ToLower(found)
		if _, ok := declared[key]; ok {
			continue
		}
		if reason, ok := nonObjectHashColumns[key]; ok {
			t.Logf("reference-looking column %s is exempt: %s", found, reason)
			continue
		}
		t.Errorf("migration adds reference-looking column %s but ledgerReferenceColumns does not include it: the retention set would not protect those objects", found)
	}

	// The narrow diagnostic view must remain a subset of the wide contract.
	for _, c := range renderArtifactReferenceColumns {
		if _, ok := declared[strings.ToLower(c.Table+"."+c.Column)]; !ok {
			t.Errorf("narrow reference column %s.%s is not in the wide reference set", c.Table, c.Column)
		}
	}
}

// TestLedgerReferenceQueryProjectsEveryColumn proves the SQL is a projection of
// the declaration, not a parallel hand-written list.
func TestLedgerReferenceQueryProjectsEveryColumn(t *testing.T) {
	for _, c := range ledgerReferenceColumns {
		fragment := "SELECT " + c.Column + " FROM " + c.Table
		if !strings.Contains(ledgerReferenceQuery, fragment) {
			t.Errorf("ledgerReferenceQuery is missing %q", fragment)
		}
	}
	if got, want := strings.Count(ledgerReferenceQuery, "UNION"), len(ledgerReferenceColumns)-1; got != want {
		t.Errorf("ledgerReferenceQuery has %d UNIONs, want %d (one per extra column)", got, want)
	}
	if !strings.Contains(ledgerReferenceQuery, "ORDER BY 1") {
		t.Error("ledgerReferenceQuery must end with ORDER BY 1")
	}
}

// queueObjectReferenceColumns parses the embedded migrations and returns the
// columns whose names look like object references. The queue owns these; the
// PipelineGen catalog columns are an external contract and are not embedded
// here.
func queueObjectReferenceColumns(t *testing.T) []string {
	t.Helper()
	names, err := migrations.Names()
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	seen := map[string]bool{}
	var out []string
	add := func(table, column string) {
		lower := strings.ToLower(column)
		if !strings.Contains(lower, "sha256") && !strings.Contains(lower, "storage_key") && !strings.HasSuffix(lower, "_hash") {
			return
		}
		key := strings.ToLower(table + "." + column)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, key)
	}
	for _, name := range names {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatalf("read migration %s: %v", name, err)
		}
		script := string(raw)
		for _, match := range createTableRE.FindAllStringSubmatch(script, -1) {
			table, body := match[1], match[2]
			for _, col := range columnLineRE.FindAllStringSubmatch(body, -1) {
				switch strings.ToLower(col[1]) {
				case "primary", "foreign", "unique", "check", "constraint", "exclude", "like":
					continue
				}
				add(table, col[1])
			}
		}
		for _, match := range alterTableRE.FindAllStringSubmatch(script, -1) {
			table, body := match[1], match[2]
			for _, col := range addColumnRE.FindAllStringSubmatch(body, -1) {
				add(table, col[1])
			}
		}
	}
	return out
}
