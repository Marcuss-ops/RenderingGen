# RenderingGen — measurements for the 3 December 2026 audit

**Repository:** `Marcuss-ops/RenderingGen`
**Checkout:** `main`, baseline `e899708` plus this campaign's working tree
**Measured:** 3 December 2026
**Toolchain:** Go 1.25.9, `gocyclo v0.6.0`, `gocognit v1.2.0`, `dupl v1.1.0`,
`deadcode v0.36.0`
**Host:** Intel Xeon E3-12xx v2, NVIDIA RTX A4000 (16 GiB), PostgreSQL 16
container on `127.0.0.1:16432`

These are measurements, not acceptance claims. The thresholds from the audit
(file > 500 LOC, function > 10 cyclomatic, > 15 cognitive, > 5 parameters,
package > 25 sources, zero cycles, zero business-rule duplication, zero dead
code) are review triggers. A threshold breach is not by itself a defect, and a
number below a threshold is not by itself a guarantee.

## 1. Corpus

| Module | Production `.go` files | Test `.go` files | Internal packages |
|--------|------------------------|------------------|-------------------|
| `renderinggen` | 286 | 397 | 63 |
| `queue` | 54 | 90 | 14 |
| `objectstore` | 13 | 14 | 4 |
| **Total** | **353** | **501** | **81** |

The audit counted 354 production and 499 test files on `main`; the small
difference is the campaign's added tests and helpers, not a structural change.

## 2. Churn — last 30 days (since 3 November 2026)

98 commits touched the repository in the window. File touches by package,
which is the comparable form of the audit's commit counts:

| Package | File touches | Commits | Audit's commit count |
|---------|--------------|---------|----------------------|
| `renderinggen/internal/overlay` | 617 | 55 | 56 |
| `renderinggen/internal/processor` | 219 | 33 | 34 |
| `queue/internal/repository` | 84 | 13 | 13 |
| `queue/client` | 19 | 9 | 9 |
| `objectstore/internal/store` | 14 | 5 | 5 |

Top touched production files:

| Touches | File |
|--------:|------|
| 18 | `renderinggen/internal/overlay/semantic_compile.go` |
| 16 | `renderinggen/internal/overlay/compiler.go` |
| 12 | `renderinggen/internal/overlay/text_spec.go` |
| 11 | `renderinggen/internal/overlay/semantic_map_modern.go` |
| 11 | `renderinggen/internal/overlay/semantic_image_compile.go` |
| 10 | `renderinggen/internal/processor/prepare_stages.go` |
| 10 | `renderinggen/internal/processor/gpu_run.go` |
| 10 | `renderinggen/internal/overlay/semantic_entity_compile.go` |
| 10 | `renderinggen/internal/overlay/semantic_effects.go` |
| 9 | `renderinggen/internal/processor/store_artifact.go` |
| 9 | `renderinggen/internal/processor/processor.go` |
| 9 | `renderinggen/internal/overlay/semantic_map.go` |

The two highest-churn files are the same compile pipeline
(`semantic_compile.go` → `compiler.go`), which is why a package split would not
by itself reduce change amplification: a change still crosses both files.

## 3. File size

35 production files exceed the 500-LOC review threshold. The ten largest by
bytes (the audit's unit) are:

| Bytes | File |
|------:|------|
| 34,949 | `queue/client/client.go` |
| 33,780 | `renderinggen/internal/overlay/semantic_contract_types.go` |
| 33,610 | `renderinggen/internal/overlay/semantic_map.go` |
| 33,108 | `queue/internal/repository/memory/repository.go` |
| 28,643 | `renderinggen/internal/motion/types.go` |
| 28,333 | `queue/internal/repository/postgres/repository.go` |
| 28,323 | `renderinggen/internal/overlay/semantic_image_compile.go` |
| 28,153 | `renderinggen/internal/overlay/semantic_editorial_compositions.go` |
| 28,065 | `renderinggen/internal/overlay/selection_model.go` |
| 27,827 | `renderinggen/internal/chronon/telemetry.go` |

The declaration-heavy files (`semantic_contract_types.go`, `motion/types.go`)
are not equivalent to a 700-line orchestration function; size alone did not
drive a split. The three repository/CLI files (`client.go`, `memory`,
`postgres`) are implementation surfaces that must remain behaviorally parallel.

## 4. Dependency graph

Fan-in is the number of internal packages importing the package; fan-out is the
number of internal packages it imports.

| Module | Package | Fan-in | Fan-out |
|--------|---------|-------:|--------:|
| `renderinggen` | `internal/overlay` | 11 | 13 |
| `renderinggen` | `internal/chronon` | 9 | — |
| `renderinggen` | `internal/processor` | — | 14 |
| `renderinggen` | `cmd/renderinggen` | — | 19 |
| `queue` | `internal/model` | 7 | — |
| `queue` | `client` | 6 | — |
| `queue` | `internal/repository` | 6 | — |
| `objectstore` | `internal/store` | 2 | 0 |

Go rejects import cycles at compile time, so the graph has **0 import cycles**
by construction. There are no cross-module import cycles either: `renderinggen`
depends on `queue` through its `replace` directive, and `queue` does not import
`renderinggen`.

`overlay` is a hub (11 importers, 13 imports), not a leaf that can be moved
without touching its importers. That is the structural reason the audit's
"God Package" concern is real but does not imply a mechanical split.

## 5. Complexity

With test files excluded (re-measured 2026-12-03 after both admission
decompositions; the working tree also carries unrelated in-flight chain work):

| Metric | Threshold | Production functions over threshold |
|--------|-----------|-------------------------------------:|
| Cyclomatic (`gocyclo`) | > 10 | **308** |
| Cognitive (`gocognit`) | > 15 | **224** |

The worst production offenders:

| Cyclomatic | Cognitive | Function | File |
|-----------:|----------:|----------|------|
| 49 | 95 | `(*Document).Admit` | `internal/overlay/editoriallayers/document.go:220` |
| 49 | 60 | `ValidateDefinition` | `internal/motion/types.go:401` |
| 45 | 53 | `validateVisualAccentsV1Family` | `internal/motion/types.go:572` |
| 43 | — | `validateImageGroupV1` | `internal/motion/validate_image_group_v1.go:5` |
| 43 | 60 | `validateEntityPresentationCatalog` | `internal/motion/presentation_catalog.go:48` |
| 42 | — | `validateMapLODs` | `internal/overlay/semantic_map.go:488` |
| 42 | 45 | `validatePremiumComponentShape` | `internal/motion/validate_image_premium_v1.go:169` |
| 40 | — | `(*Plan).ResolveMapCalloutGeometry` | `internal/overlay/editoriallayers/map_callout.go:41` |
| 35 | 73 | `validateSchemaKeywords` | `internal/schemaval/schemaval.go:298` |
| — | 73 | `runPrepPool` | `cmd/renderinggen/worker_pools.go:105` |
| — | 68 | `(*IPCClient).requestRenderWithProgress` | `internal/chronon/ipc_watchdog.go:44` |

`attachEditorialEntityData` and `attachEditorialMapCallouts` left this table on
2026-12-03. Characterization tests pin their exact rejection messages and their
admitted state (goldens under `internal/overlay/testdata/`) before each split,
then each function was decomposed by responsibility with no change to any
message, to the order of the gates, or to the plan emitted:

| Function | Before | After |
|----------|-------:|------:|
| `attachEditorialEntityData` | 63/65 | **13/12** |
| `attachEditorialMapCallouts` | 61/59 | **11/10** |

The largest new helpers are `validateEntityAttachmentMember` (13/4) and
`validateMapCalloutMember` (12/2); every other helper is at 10 or below. Both
original functions remain above cyclomatic 10, so the split adds two functions
to that count while removing both cognitive violations.

The global count moved 304→308 over cyclomatic 10 and 225→224 over cognitive
15. Two of the four new cyclomatic entries are not from these refactors: the
same working tree carries in-flight chain work (`attachmentParentItem` 15 and
`chooseAttachmentPosition` newly over 10). The measured contribution of the two
decompositions is +2 cyclomatic entries (the new helpers) and −2 cognitive
entries.

The campaign did not chase these numbers. `ParentFinalizer.finalize` — the hot
path changed here — is below the top-25 threshold and was split by
responsibility (`claimParentFinalization`, `finalizeExisting`,
`recordParentRetry`, `publishParent`), not to move a score.

The 304/225 audit baseline is the reason a hard CI threshold was not added in
this campaign: it would fail on day one, and a gate that is immediately disabled is
not a gate. See `00-AUDIT-RESPONSE.md` §16.

## 6. Duplication

`dupl -t 120` over `renderinggen` reports **3 clone groups**:

1. `internal/overlay/compile_path_bench_test.go:63,79` and `:86,102` — two
   benchmark bodies (test-only).
2. `cmd/date-animation/main.go:150,181` and `cmd/map-tactical-fill/main.go:124,153`
   — CLI flag/output boilerplate shared by two independent commands.
3. `internal/overlay/animation_group_render_canary_test.go:569,596` and
   `:598,625` — two canary table entries (test-only).

There is **no clone group in production library code at this threshold**. The
two-command clone is boilerplate, not a business rule; the test clones are
table shape. The 29 November campaign measured 0 groups at `-t 80`; the
difference is the lower threshold plus new tests, not a regression in shared
domain logic.

## 7. Dead code

`make deadcode` (deadcode v0.36.0, `-test`) reports:

- `renderinggen`: **clean**
- `objectstore`: **clean**
- `queue`: only the documented cross-module exports are unreachable (the
  worker imports the client from another module, so those symbols cannot appear
  in this module's call graph)

One unreachable helper was found and deleted in this pass:
`inkLineBands` in `internal/overlay/phrase_long_lines_pixel_test.go` (unused;
`inkLineBandsRGBA` is the caller). The gate is now clean again.

## 8. Benchmarks and profiles

One iteration per benchmark (`-benchtime=1x`), so these are shape checks, not
statistical results:

| Benchmark | Time | Allocations |
|-----------|-----:|-------------|
| `BenchmarkCompileSemantic` (overlay) | 110.6 ms/op | — |
| `BenchmarkCompileSemanticChain` | 2.78 ms/op | — |
| `BenchmarkCompileSemanticModernMap` | 3.67 ms/op | — |
| `BenchmarkOverlayCompileSemantic` (processor) | 5.47 ms/op | 424 KB, 4,464 allocs |
| `BenchmarkPrepareJob` | 341 ms/op | 15.1 MB, 1,442,275 allocs |
| `BenchmarkCanonicalizeOutputDecision/source_probe` | 367 ms/op | 77.9 KB, 1,077 allocs |
| `BenchmarkCanonicalizeOutputDecision/receipt-certified` | 0.708 ms/op | 5.2 KB, 64 allocs |
| `BenchmarkHashioSHA256` | 7.73 s/op | 34.73 MB/s |

Profiles from a single focused finalizer test:

- CPU: 203 ms wall, only 10 ms sampled, all in GC mark; no application
  hotspot.
- Heap: 11.1 MB total; top allocations are `pprof.StartCPUProfile`, JSON
  decoding, `allocm`, `motion.validateEntityPresentationCatalog`, and
  `countryflags.load`.
- Mutex: 129 µs total, all runtime unlock; no contention signal.

These samples are too small to support a performance claim. They establish that
no obvious CPU or lock hotspot appears in the parent-finalization unit path; a
production profile would need sustained load.

A real-engine canary was run with `CHRONON_BIN=/usr/local/bin/chronon3d_cli`:
`TestEditorialEntityAttachmentRenderCanary` passed in **9.24 s**, with GPU
memory around 5.5 GiB and utilization sampled at 0–6% (1 s sampling interval;
the render is short). This proves the Vulkan path executes on this host. It is
not a throughput measurement.

## 9. PostgreSQL

The full queue migration/repository suite ran against a real PostgreSQL 16
container with `RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1`: **all green**,
`internal/repository/postgres` in 30.36 s, including the new Memory/PostgreSQL
parent-parity subtest.

A synthetic `EXPLAIN (ANALYZE, BUFFERS)` was run on the exact claim predicate
with 20,000 pending jobs, 500 parent jobs and 500 child rows:

```text
Limit
  -> LockRows
       -> Sort (quicksort, 3216 kB)
            -> Hash Right Anti Join
                 Hash Cond: child.parent_job_id = render_jobs.id
                 -> Bitmap Heap Scan on render_jobs child
                      -> Bitmap Index Scan on idx_render_jobs_parent_chunk
                 -> Hash (21,000 rows)
                      -> Seq Scan on render_jobs
                           Filter: state IN ('pending','rendered')
                                   AND execution_policy <> 'gpu_only'
                                   AND (not_before IS NULL OR not_before <= now())
Execution Time: 55.373 ms
Buffers: shared hit=458
```

The planner did **not** use `render_jobs_claim_due_idx` at this cardinality: it
scanned all 21k claimable rows, sorted them by `queued_at`, and anti-joined the
500 children. The parent side uses `idx_render_jobs_parent_chunk`; the sort and
the 21k-row scan dominate. This is a measured characteristic, not a production
plan: the row mix is synthetic and every row is claimable. A follow-up should
test a partial ordered index for the common `not_before IS NULL` case (or a
`UNION ALL` of the due and not-yet-due branches) against a production-shaped
mix before changing the schema. No migration was added here.

## 10. Limits

- No production job corpus, so no production `EXPLAIN`, index selectivity, or
  lock-contention measurement.
- No end-to-end producer → queue → Chronon throughput run; only compile
  benchmarks and one 9.24 s canary.
- CPU/heap/mutex profiles are test-scoped, not sustained-load profiles.
- No CI run from this checkout; the same commands were run locally.
- The working tree contains concurrent changes from another process (queue
  retry idempotency and pinned-font retention). Those are not claimed as this
  campaign's work.
