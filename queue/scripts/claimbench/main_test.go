package main

import (
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository/postgres"
)

// TestBaselineSQLUsesCanonicalPredicate keeps the benchmark honest: it must
// measure the same predicate the worker executes, not a hand-written copy that
// silently drifts after a claim change.
func TestBaselineSQLUsesCanonicalPredicate(t *testing.T) {
	predicate := postgres.ClaimPredicateSQL("now()", "'gpu_only'", "false")
	if !strings.Contains(baselineSQL, predicate) {
		t.Fatalf("baselineSQL does not contain the canonical claim predicate:\n%s", baselineSQL)
	}
	for _, fragment := range []string{"state IN ('pending', 'rendered')", "ORDER BY queued_at ASC", "FOR UPDATE SKIP LOCKED", "LIMIT 1"} {
		if !strings.Contains(baselineSQL, fragment) {
			t.Errorf("baselineSQL is missing %q", fragment)
		}
	}
}
