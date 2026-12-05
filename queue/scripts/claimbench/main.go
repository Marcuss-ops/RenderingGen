// Command claimbench measures the queue claim query against a parametric,
// versioned backlog shape. It exists to answer RG-AUD-03 with numbers instead
// of a guess: at which cardinality does the claim stop being cheap, which
// access path does the planner choose, and does a partial index or a split
// UNION ALL change it.
//
// The dataset is deterministic and its mix is part of this file, so a later
// run can reproduce the same shape:
//
//	rows in one 100-row block
//	  1..5    assembly anchors (pending parents with two chunk children)
//	  6..15   chunk children (pending, one parent each, 2 per anchor)
//	  16..20  deferred jobs (pending, not_before = now + 1h)
//	  21..30  GPU-only jobs (pending, invisible to a worker without proof)
//	  31..35  rendered jobs (publication-only retry, claimable)
//	  0,36..99 plain pending jobs
//
// For a worker that cannot prove a GPU this yields 80% claimable rows: 65
// plain + 10 children + 5 rendered. The remaining 20% exercise exactly the
// predicates the claim must filter (future not_before, gpu_only, anchors with
// children). The percentages are an ASSUMPTION about a mixed backlog, not a
// production measurement; the report prints the realised counts next to every
// cardinality so the assumption is auditable.
//
// The command refuses a database whose name is not explicitly test-shaped,
// because it TRUNCATEs render_jobs. Point TEST_DATABASE_URL at a throwaway
// database (the local compose container is fine).
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/migrate"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository/postgres"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const insertDatasetSQL = `
INSERT INTO render_jobs (
    id, job_type, state, render_plan, queued_at, not_before,
    execution_policy, parent_job_id, chunk_index
)
SELECT
    CASE
        WHEN g % 100 BETWEEN 1 AND 5 THEN 'anchor-' || g
        WHEN g % 100 BETWEEN 6 AND 15 THEN 'child-' || g
        ELSE 'job-' || g
    END,
    'render',
    CASE WHEN g % 100 BETWEEN 31 AND 35 THEN 'rendered' ELSE 'pending' END,
    '{}'::jsonb,
    now() - ((g % 86400) * interval '1 second'),
    CASE WHEN g % 100 BETWEEN 16 AND 20 THEN now() + interval '1 hour' END,
    CASE WHEN g % 100 BETWEEN 21 AND 30 THEN 'gpu_only' ELSE 'gpu_preferred' END,
    CASE WHEN g % 100 BETWEEN 6 AND 15
         THEN 'anchor-' || ((g / 100) * 100 + 1 + ((g % 100 - 6) % 5))
    END,
    CASE WHEN g % 100 BETWEEN 6 AND 15
         THEN ((g % 100 - 6) / 5)
         ELSE 0
    END
FROM generate_series(1, $1) AS g`

const realiseSQL = `
SELECT
    count(*) FILTER (WHERE parent_job_id IS NULL AND not_before IS NULL
                       AND state = 'pending' AND execution_policy <> 'gpu_only'
                       AND NOT EXISTS (SELECT 1 FROM render_jobs child
                                       WHERE child.parent_job_id = render_jobs.id)) AS plain_pending,
    count(*) FILTER (WHERE parent_job_id IS NOT NULL) AS children,
    count(*) FILTER (WHERE not_before IS NOT NULL) AS deferred,
    count(*) FILTER (WHERE execution_policy = 'gpu_only') AS gpu_only,
    count(*) FILTER (WHERE state = 'rendered') AS rendered,
    count(*) FILTER (WHERE parent_job_id IS NULL
                       AND NOT EXISTS (SELECT 1 FROM render_jobs child WHERE child.parent_job_id = render_jobs.id)
                       AND (not_before IS NULL OR not_before <= now())
                       AND execution_policy <> 'gpu_only') AS claimable_without_gpu,
    count(*) AS total
FROM render_jobs`

// baselineSQL is the production predicate from
// internal/repository/postgres/claim.go, projected through the canonical
// builder with the four bind values inlined: $1 = now, $2 = 1, $3 = 'gpu_only',
// $4 = false (a worker without GPU proof). Inlining is deliberate: the planner
// sees constants, as it does on the custom plan the extended protocol builds
// for the first executions of the claim. The predicate text itself is not
// copied here, so a claim change cannot leave the benchmark behind.
var baselineSQL = `
SELECT id FROM render_jobs
WHERE ` + stateFilterLiteral + `
  AND ` + postgres.ClaimPredicateSQL("now()", "'gpu_only'", "false") + `
ORDER BY queued_at ASC
FOR UPDATE SKIP LOCKED
LIMIT 1`

const stateFilterLiteral = `state IN ('pending', 'rendered')`

// nullBranchSQL is the first half of the split: only jobs that are due now.
const nullBranchSQL = `
SELECT id FROM render_jobs
WHERE state IN ('pending', 'rendered')
  AND not_before IS NULL
  AND (execution_policy <> 'gpu_only' OR false)
  AND NOT EXISTS (
      SELECT 1 FROM render_jobs AS child
      WHERE child.parent_job_id = render_jobs.id)
ORDER BY queued_at ASC
FOR UPDATE SKIP LOCKED
LIMIT 1`

// scheduledBranchSQL is the second half: only deferred jobs whose time is due.
const scheduledBranchSQL = `
SELECT id FROM render_jobs
WHERE state IN ('pending', 'rendered')
  AND not_before IS NOT NULL
  AND not_before <= now()
  AND (execution_policy <> 'gpu_only' OR false)
  AND NOT EXISTS (
      SELECT 1 FROM render_jobs AS child
      WHERE child.parent_job_id = render_jobs.id)
ORDER BY queued_at ASC
FOR UPDATE SKIP LOCKED
LIMIT 1`

// unionSelectionSQL is the ticket's UNION ALL shape. It cannot carry FOR
// UPDATE (PostgreSQL rejects locking a UNION), so it measures the selection
// cost of the two-branch rewrite; the production variant would run the two
// branches inside the claim transaction, which the branch metrics above
// measure directly.
const unionSelectionSQL = `
SELECT id FROM (
    (SELECT id, queued_at FROM render_jobs
     WHERE state IN ('pending', 'rendered')
       AND not_before IS NULL
       AND (execution_policy <> 'gpu_only' OR false)
       AND NOT EXISTS (
           SELECT 1 FROM render_jobs AS child
           WHERE child.parent_job_id = render_jobs.id)
     ORDER BY queued_at ASC
     LIMIT 1)
    UNION ALL
    (SELECT id, queued_at FROM render_jobs
     WHERE state IN ('pending', 'rendered')
       AND not_before IS NOT NULL
       AND not_before <= now()
       AND (execution_policy <> 'gpu_only' OR false)
       AND NOT EXISTS (
           SELECT 1 FROM render_jobs AS child
           WHERE child.parent_job_id = render_jobs.id)
     ORDER BY queued_at ASC
     LIMIT 1)
) due
ORDER BY queued_at ASC
LIMIT 1`

type indexSpec struct {
	name string
	ddl  string
}

// The index specs are declared individually, not in a var block: the
// architecture dead-export scanner is line-based, and a multi-line raw string
// inside a block reads its continuation line (WHERE ...) as a declaration.
var partialQueuedAtIndex = indexSpec{
	name: "claimbench_partial_queued_at_idx",
	ddl: `CREATE INDEX claimbench_partial_queued_at_idx ON render_jobs (queued_at)
		WHERE not_before IS NULL AND state IN ('pending', 'rendered')`,
}

var partialStateQueuedAtIndex = indexSpec{
	name: "claimbench_partial_state_queued_at_idx",
	ddl: `CREATE INDEX claimbench_partial_state_queued_at_idx ON render_jobs (state, queued_at)
		WHERE not_before IS NULL`,
}

var scheduledIndex = indexSpec{
	name: "claimbench_scheduled_idx",
	ddl: `CREATE INDEX claimbench_scheduled_idx ON render_jobs (not_before, queued_at)
		WHERE not_before IS NOT NULL AND state IN ('pending', 'rendered')`,
}

// The three order indexes below can serve the UNCHANGED production predicate:
// an index on queued_at produces the ORDER BY order directly, and a partial
// predicate the query logically implies is usable by the planner. This is the
// low-risk alternative to rewriting the claim.
var queuedAtIndex = indexSpec{
	name: "claimbench_queued_at_idx",
	ddl:  `CREATE INDEX claimbench_queued_at_idx ON render_jobs (queued_at)`,
}

var claimableOrderIndex = indexSpec{
	name: "claimbench_claimable_order_idx",
	ddl: `CREATE INDEX claimbench_claimable_order_idx ON render_jobs (queued_at)
		WHERE state IN ('pending', 'rendered')`,
}

var claimableOrderNoGPUIndex = indexSpec{
	name: "claimbench_claimable_order_nogpu_idx",
	ddl: `CREATE INDEX claimbench_claimable_order_nogpu_idx ON render_jobs (queued_at)
		WHERE state IN ('pending', 'rendered') AND execution_policy <> 'gpu_only'`,
}

type scenario struct {
	name   string
	query  string
	index  *indexSpec
	reason string
}

type metric struct {
	Cardinality  int
	Scenario     string
	Reason       string
	PlanningMS   float64
	ExecutionMS  float64
	RootRows     float64
	PlanRows     float64
	SharedBlocks int64
	Chain        string
	Indexes      []string
}

type planDoc struct {
	Plan          map[string]any `json:"Plan"`
	PlanningTime  float64        `json:"Planning Time"`
	ExecutionTime float64        `json:"Execution Time"`
}

type mixCounts struct {
	PlainPending        int64
	Children            int64
	Deferred            int64
	GPUOnly             int64
	Rendered            int64
	ClaimableWithoutGPU int64
	Total               int64
}

func main() {
	dsn := flag.String("dsn", os.Getenv("TEST_DATABASE_URL"), "PostgreSQL DSN for a throwaway test database")
	rowsFlag := flag.String("rows", "10000,100000,1000000", "comma-separated cardinalities")
	out := flag.String("out", "../docs/evidence/render-audit-20261203/claim-matrix.md", "markdown report path")
	flag.Parse()

	if strings.TrimSpace(*dsn) == "" {
		fatalf("missing -dsn (or TEST_DATABASE_URL)")
	}
	if err := requireTestDatabase(*dsn); err != nil {
		fatalf("%v", err)
	}
	cardinalities, err := parseRows(*rowsFlag)
	if err != nil {
		fatalf("%v", err)
	}

	ctx := context.Background()
	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		fatalf("open: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		fatalf("ping: %v", err)
	}
	if err := migrate.Apply(ctx, db); err != nil {
		fatalf("migrate: %v", err)
	}

	scenarios := []scenario{
		{
			name:   "baseline (production predicate)",
			query:  baselineSQL,
			reason: "the exact claim predicate the worker executes today",
		},
		{
			name:   "baseline + order index (queued_at)",
			query:  baselineSQL,
			index:  &queuedAtIndex,
			reason: "unchanged predicate; a full queued_at index can supply the ORDER BY",
		},
		{
			name:   "baseline + claimable order index",
			query:  baselineSQL,
			index:  &claimableOrderIndex,
			reason: "unchanged predicate; partial on the states the claim can take",
		},
		{
			name:   "baseline + claimable order index without gpu_only",
			query:  baselineSQL,
			index:  &claimableOrderNoGPUIndex,
			reason: "unchanged predicate; partial also excludes rows a non-GPU worker cannot take",
		},
		{
			name:   "split: due-now branch",
			query:  nullBranchSQL,
			reason: "first half of a two-branch claim; can use a not_before IS NULL index",
		},
		{
			name:   "split: scheduled branch",
			query:  scheduledBranchSQL,
			reason: "second half of a two-branch claim; only due deferred rows",
		},
		{
			name:   "union-all selection",
			query:  unionSelectionSQL,
			reason: "selection cost of the ticket's UNION ALL shape (no FOR UPDATE)",
		},
		{
			name:   "split + partial (queued_at) index",
			query:  nullBranchSQL,
			index:  &partialQueuedAtIndex,
			reason: "index ordered by the claim's ORDER BY for the common due-now case",
		},
		{
			name:   "split + partial (state, queued_at) index",
			query:  nullBranchSQL,
			index:  &partialStateQueuedAtIndex,
			reason: "state-leading partial index: the ticket's alternative shape",
		},
		{
			name:   "split + scheduled partial index",
			query:  scheduledBranchSQL,
			index:  &scheduledIndex,
			reason: "index for the deferred branch's not_before <= now() filter",
		},
	}

	var all []metric
	var mixes []mixCounts
	for _, n := range cardinalities {
		fmt.Fprintf(os.Stderr, "=== cardinality %d ===\n", n)
		counts, err := resetDataset(ctx, db, n)
		if err != nil {
			fatalf("dataset %d: %v", n, err)
		}
		mixes = append(mixes, counts)
		fmt.Fprintf(os.Stderr, "  realised mix: %+v\n", counts)

		for _, s := range scenarios {
			m, err := runScenario(ctx, db, n, s)
			if err != nil {
				fatalf("scenario %q at %d rows: %v", s.name, n, err)
			}
			all = append(all, m)
			fmt.Fprintf(os.Stderr, "  %-42s %8.2f ms  %s\n", s.name, m.ExecutionMS, m.Chain)
		}
	}

	report := renderReport(*dsn, cardinalities, mixes, all)
	if dir := filepath.Dir(*out); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(*out, []byte(report), 0o644); err != nil {
		fatalf("write report: %v", err)
	}
	fmt.Fprintf(os.Stderr, "report written to %s\n", *out)
}

func parseRows(raw string) ([]int, error) {
	var rows []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid cardinality %q", part)
		}
		rows = append(rows, n)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no cardinality requested")
	}
	return rows, nil
}

func requireTestDatabase(dsn string) error {
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("parse DSN: %w", err)
	}
	name := strings.ToLower(strings.TrimSpace(config.Database))
	if name == "" || !(strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test")) {
		return fmt.Errorf("refusing database %q: claimbench TRUNCATEs render_jobs, so its name must start with test_ or end with _test", name)
	}
	return nil
}

// resetDataset truncates and regenerates the backlog, then analyses it and
// returns the realised mix. The notification trigger is disabled for the bulk
// insert: it is per-row, and a million NOTIFY payloads measures the trigger,
// not the claim.
func resetDataset(ctx context.Context, db *sql.DB, rows int) (mixCounts, error) {
	if _, err := db.ExecContext(ctx, `TRUNCATE render_jobs CASCADE`); err != nil {
		return mixCounts{}, err
	}
	for _, ix := range []indexSpec{partialQueuedAtIndex, partialStateQueuedAtIndex, scheduledIndex,
		queuedAtIndex, claimableOrderIndex, claimableOrderNoGPUIndex} {
		if _, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS `+ix.name); err != nil {
			return mixCounts{}, err
		}
	}
	// Migration 035 now creates the winning index on a fresh database. Drop it
	// for the measurement so the baseline really is the pre-decision schema;
	// the candidate scenarios recreate the shape they measure. This database is
	// disposable by construction (requireTestDatabase).
	if _, err := db.ExecContext(ctx, `DROP INDEX IF EXISTS render_jobs_claim_order_idx`); err != nil {
		return mixCounts{}, err
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE render_jobs DISABLE TRIGGER render_jobs_notify_claimable`); err != nil {
		return mixCounts{}, err
	}
	if _, err := db.ExecContext(ctx, insertDatasetSQL, rows); err != nil {
		return mixCounts{}, err
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE render_jobs ENABLE TRIGGER render_jobs_notify_claimable`); err != nil {
		return mixCounts{}, err
	}
	if _, err := db.ExecContext(ctx, `ANALYZE render_jobs`); err != nil {
		return mixCounts{}, err
	}
	return readMix(ctx, db)
}

func readMix(ctx context.Context, db *sql.DB) (mixCounts, error) {
	var m mixCounts
	err := db.QueryRowContext(ctx, realiseSQL).Scan(
		&m.PlainPending, &m.Children, &m.Deferred, &m.GPUOnly, &m.Rendered,
		&m.ClaimableWithoutGPU, &m.Total)
	return m, err
}

func runScenario(ctx context.Context, db *sql.DB, cardinality int, s scenario) (metric, error) {
	if s.index != nil {
		if _, err := db.ExecContext(ctx, s.index.ddl); err != nil {
			return metric{}, fmt.Errorf("create index %s: %w", s.index.name, err)
		}
		if _, err := db.ExecContext(ctx, `ANALYZE render_jobs`); err != nil {
			return metric{}, err
		}
		defer func() {
			_, _ = db.ExecContext(context.Background(), `DROP INDEX IF EXISTS `+s.index.name)
		}()
	}
	m, err := measure(ctx, db, s.query)
	if err != nil {
		return metric{}, err
	}
	m.Cardinality = cardinality
	m.Scenario = s.name
	m.Reason = s.reason
	return m, nil
}

func measure(ctx context.Context, db *sql.DB, query string) (metric, error) {
	var raw []byte
	if err := db.QueryRowContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+query).Scan(&raw); err != nil {
		return metric{}, err
	}
	var docs []planDoc
	if err := json.Unmarshal(raw, &docs); err != nil {
		return metric{}, fmt.Errorf("decode plan: %w", err)
	}
	if len(docs) != 1 {
		return metric{}, fmt.Errorf("plan documents = %d, want 1", len(docs))
	}
	root := docs[0].Plan
	indexes := map[string]struct{}{}
	var shared int64
	walkPlan(root, func(node map[string]any) {
		if name, ok := node["Index Name"].(string); ok && name != "" {
			indexes[name] = struct{}{}
		}
		shared += int64Of(node["Shared Hit Blocks"]) + int64Of(node["Shared Read Blocks"])
	})
	names := make([]string, 0, len(indexes))
	for name := range indexes {
		names = append(names, name)
	}
	sort.Strings(names)
	return metric{
		PlanningMS:   docs[0].PlanningTime,
		ExecutionMS:  docs[0].ExecutionTime,
		RootRows:     float64Of(root["Actual Rows"]),
		PlanRows:     float64Of(root["Plan Rows"]),
		SharedBlocks: shared,
		Chain:        planChain(root),
		Indexes:      names,
	}, nil
}

func walkPlan(node map[string]any, fn func(map[string]any)) {
	if node == nil {
		return
	}
	fn(node)
	children, _ := node["Plans"].([]any)
	for _, child := range children {
		if m, ok := child.(map[string]any); ok {
			walkPlan(m, fn)
		}
	}
}

func planChain(node map[string]any) string {
	var parts []string
	for depth := 0; node != nil && depth < 10; depth++ {
		desc, _ := node["Node Type"].(string)
		if name, _ := node["Index Name"].(string); name != "" {
			desc += " using " + name
		} else if name, _ := node["Relation Name"].(string); name != "" {
			desc += " on " + name
		}
		parts = append(parts, desc)
		children, _ := node["Plans"].([]any)
		if len(children) == 0 {
			break
		}
		node, _ = children[0].(map[string]any)
	}
	return strings.Join(parts, " -> ")
}

func float64Of(v any) float64 {
	f, _ := v.(float64)
	return f
}

func int64Of(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

func renderReport(_ string, cardinalities []int, mixes []mixCounts, metrics []metric) string {
	var b strings.Builder
	b.WriteString("# RG-AUD-03 — claim query matrix\n\n")
	b.WriteString("Generated by `go run ./scripts/claimbench` (queue module). The dataset generator is\n")
	b.WriteString("versioned in `queue/scripts/claimbench/main.go`; the mix is documented in the\n")
	b.WriteString("command header. This report is a synthetic matrix, not a production cardinality.\n\n")
	b.WriteString("## Dataset shape\n\n")
	b.WriteString("| rows (base) | plain pending | children | deferred | gpu_only | rendered | claimable without GPU | total |\n")
	b.WriteString("|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for i, n := range cardinalities {
		m := mixes[i]
		fmt.Fprintf(&b, "| %d | %d | %d | %d | %d | %d | %d | %d |\n",
			n, m.PlainPending, m.Children, m.Deferred, m.GPUOnly, m.Rendered, m.ClaimableWithoutGPU, m.Total)
	}
	b.WriteString("\nThe percentages are an explicit assumption: 5% anchors, 10% children, 5%\n")
	b.WriteString("deferred, 10% GPU-only, 5% rendered, 65% plain pending. A worker that cannot\n")
	b.WriteString("prove a GPU therefore sees 80% of the backlog as claimable.\n\n")
	b.WriteString("## Measurements\n\n")
	b.WriteString("`EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)`, `LIMIT 1`, bind parameters inlined\n")
	b.WriteString("(`now()`, `limit=1`, `gpu_only`, `workerProvesGPU=false`). Times are milliseconds.\n\n")
	for _, n := range cardinalities {
		fmt.Fprintf(&b, "### %d rows\n\n", n)
		b.WriteString("| scenario | exec ms | plan ms | shared blocks | root rows | plan | index used |\n")
		b.WriteString("|---|---:|---:|---:|---:|---|---|\n")
		for _, m := range metrics {
			if m.Cardinality != n {
				continue
			}
			indexes := "-"
			if len(m.Indexes) > 0 {
				indexes = "`" + strings.Join(m.Indexes, "`, `") + "`"
			}
			fmt.Fprintf(&b, "| %s | %.2f | %.2f | %d | %.0f | %s | %s |\n",
				m.Scenario, m.ExecutionMS, m.PlanningMS, m.SharedBlocks, m.RootRows, m.Chain, indexes)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Scenario rationale\n\n")
	seen := map[string]bool{}
	for _, m := range metrics {
		if seen[m.Scenario] {
			continue
		}
		seen[m.Scenario] = true
		fmt.Fprintf(&b, "- **%s** — %s\n", m.Scenario, m.Reason)
	}
	b.WriteString("\n## Decision\n\n")
	b.WriteString("Filled from these numbers; see `03-PIANO-QUERY-CLAIM-POSTGRES.md` for the\n")
	b.WriteString("accepted/rejected alternative and, when an index wins, the migration.\n")
	return b.String()
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "claimbench: "+format+"\n", args...)
	os.Exit(1)
}
