# RenderingGen — response to the 3 December 2026 architecture audit

**Repository:** `Marcuss-ops/RenderingGen`
**Source branch:** `main` at `e899708` plus this campaign's working tree
**Campaign date:** 3 December 2026
**Input:** the 16-item, four-phase roadmap in the 3 December audit.

Every item below is answered with what was changed or measured **in this
checkout**. A finding is not called fixed because the audit named it. The
measurements behind the Phase 3/4 statements are in
[`MEASUREMENTS.md`](MEASUREMENTS.md).

## Headline

| # | Phase | Item | Status |
|---|-------|------|--------|
| 1 | 1 — Correctness | Eliminate false-success paths | **Closed** |
| 2 | 1 — Correctness | Verify artifact lifecycle during retention | **Closed** |
| 3 | 1 — Correctness | Unify Drive publication guarantees | **Closed** |
| 4 | 1 — Correctness | Correct diagnostic error semantics | **Closed** |
| 5 | 2 — SSOT | Unify parent/segment publication policy | **Closed** |
| 6 | 2 — SSOT | Verify Memory/PostgreSQL parity | **Closed** |
| 7 | 2 — Resilience | Separate render, assembly and publication retries | **Closed** |
| 8 | 2 — SSOT | Verify trust and ownership boundaries | **Closed** |
| 9 | 3 — Structure | Analyse the dependency graph | **Closed — measured** |
| 10 | 3 — Structure | Measure complexity and churn per file | **Closed — measured** |
| 11 | 3 — Structure | Decompose overlay/processor where justified | **Closed — no split justified; finalizer decomposed** |
| 12 | 3 — Structure | Remove semantic duplication, dead code, YAGNI | **Closed** |
| 13 | 4 — Prevention | Profile CPU, heap, mutex and GPU | **Partial — test-scoped profiles + one real GPU canary; no production load** |
| 14 | 4 — Prevention | Analyse PostgreSQL queries and indexes | **Partial — real suite + synthetic plan; no production cardinality** |
| 15 | 4 — Prevention | Measure end-to-end throughput and latency | **Not run — no isolated end-to-end worker/dataset** |
| 16 | 4 — Prevention | Integrate anti-regression quality gates in CI | **Closed — existing hard gates verified; reproducible quality report added** |

Thirteen items are closed, two are partial because they need production-shaped
load, and one is not run because the live worker is intentionally inactive.
Item 16 is closed as a reproducible report plus the existing hard gates rather
than a new failing threshold (reason in §16).

The work that remains is tracked one ticket per problem in
[`00-INDEX.md`](00-INDEX.md): RG-AUD-01 … RG-AUD-11, with priorities,
prerequisites and the acceptance criteria still unmet.

## Phase 1 — correctness and integrity

### 1. False-success paths

Three distinct paths could report success without the evidence the contract
requires. All three now fail closed.

**Parent persistence without a store.** `persistParentArtifact` previously
built artifact metadata and returned it when `store == nil`, so a parent could
be reported complete with no uploaded bytes. It now returns an error, and
`ParentFinalizer.finalize` refuses before claiming the family, so a
misconfigured worker cannot turn a configuration error into a lease/retry
problem. `TestParentFinalizerRefusesToFinalizeWithoutStore` pins it;
`TestParentFinalizerStoresPublishesAndCompletes` also asserts the assembled
parent carries `FrameCount == 20`, `DurationUS > 0` and 1920×1080, because the
queue gate rejects an artifact without certified video facts.

**Drive “accepted” treated as “verified”.** `drive.Result` now has
`IntegrityVerified`. `Google.Publish` sets it only when the provider reported
**both** the final size and the MD5 checksum; a missing checksum leaves it
false. `publishAndVerify` rejects a result that is not verified, and the
processor reports `integrity_unverified` instead of success. The mock backend
now reports MD5 and `IntegrityVerified: true`, so the success tests exercise the
same predicate as production. Tests:
`TestGooglePublishUsesProviderReportedIntegrity`,
`TestGooglePublishWithoutProviderChecksumIsUnverified`,
`TestGooglePublishRejectsChecksumMismatch`,
`TestGooglePublishRejectsProviderSizeMismatch`,
`TestPublishEnforcesDriveInvariant`.

**Queue completion on formal metadata.** `validateArtifact` now requires a
canonical 64-lowercase-hex artifact hash, `StorageKey == ArtifactHash`, a
matching timing key/hash when a timing sidecar is present, and positive video
facts (frame count, duration, dimensions). The old gate accepted an arbitrary
string as an identity. Tests were updated across
`queue/internal/service`, `queue/internal/server` and
`queue/internal/repository/memory`; the conformance fixtures use canonical
hashes.

The trust boundary is now explicit rather than implied (see §8): the queue
validates the **shape and identity** of the claim, while the worker certifies
the **bytes** it uploaded. The queue does not stat the object store; pretending
it did would be a new network dependency on the completion path, not a stronger
guarantee.

### 2. Retention and artifact lifecycle

The TTL/LRU sweeper was age/size-only. It could delete a parent artifact still
needed by a retry, or a font shared across jobs.

`SweepOptions` now carries `Referenced map[string]struct{}`. A sweep with
`MaxAge` or `MaxBytes` set **refuses to run** with an empty reference set
(`ErrEmptyReferenceSet`); a missing/empty ledger export can no longer be read
as “nothing is referenced”. The walk protects both `Pinned` (shared assets such
as the canonical Inter fonts) and `Referenced` (queue ledger export), counts
`KeptReferenced`, and the objectstore command requires
`OBJECTSTORE_REFERENCED`, reloads it on every pass, passes it to `Sweep`, and
logs `kept_referenced`. The env example and
`docs/operations/artifact-lifecycle.md` state the operational rule: the export
must be refreshed at least once per protection window; a stale export can only
under-protect, never over-delete.

Tests: `TestSweepKeepsPinnedExpiredObject`,
`TestSweepLRUCapNeverEvictsPinnedObject`,
`TestSweepKeepsReferencedExpiredObject`,
`TestSweepLRUCapKeepsReferencedObject`, plus the refusal path in
`retention_test.go`.

Honest limit: the reference export is a periodic projection. The guarantee is
“no referenced address is deleted while the export is fresh”, not a
transactional join with PostgreSQL on every sweep.

### 3. Drive integrity

`IntegrityVerified` distinguishes three states the audit asked for:

| State | Evidence | Caller behaviour |
|-------|----------|------------------|
| Upload accepted | File ID only | not success; `publishAndVerify` rejects |
| Integrity verified | provider size **and** MD5 match | success |
| Integrity unverifiable | provider omitted one | rejected, reported as unverified |

Drive does not expose a SHA-256 of the stored object, so the comments and tests
no longer claim an end-to-end SHA-256 chain through Drive. The local
content-addressed hash is still the object-store identity; Drive integrity is
provider-reported MD5 + size. `TestGooglePublishUsesPrecomputedMD5` covers the
precomputed path, and the mock now supplies the same evidence.

### 4. Diagnostic mirror semantics

`recordArtifact` already treated the local SQLite ledger as a non-authoritative
diagnostic projection. `publishToDrive` did not: a failed `UpdateDrive` turned a
successful, verified publication into an error. It now records
`mirror_failure=1` on the artifact metrics and returns success. The primary
publication is not invalidated by a mirror that is explicitly non-authoritative.
Pinned by `TestPublishSucceedsWhenDiagnosticDriveMirrorFails`.

## Phase 2 — SSOT and resilience

### 5. One publication policy for parent and segments

`ResolvePublicationPolicy(declared string)` is the single resolver.
`ParentFinalizer.publishParent` now applies it exactly as
`Processor.Publish` does:

- omitted / `object_store_only` → store-only, even when the worker holds Drive
  credentials; records `publication_drive_skipped_policy`;
- `object_store_and_drive` without a publisher → `ErrDrivePublicationPermanent`,
  recorded through `FailPermanently`, not silently skipped;
- with a publisher → verified upload (`publishAndVerify`).

The publisher is a **capability**, never intent. Tests:
`TestParentFinalizerHonorsStoreOnlyPolicy`,
`TestParentFinalizerFailsPermanentlyWhenDriveIsRequiredButAbsent`,
`TestParentFinalizerPublishesThroughTheStagedLane`.

### 6. Memory/PostgreSQL parity

The full queue migration/repository suite ran against a real PostgreSQL 16
container with `RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1`, so a skipped database
could not masquerade as a pass. All green, including the new cross-backend
subtest:

`TestRepositoryConformance/rendered_parent_is_recoverable_and_re-claims_its_durable_artifact`

on both Memory and PostgreSQL. The new state transitions are implemented in
both backends:

- `ClaimFinalization` accepts `rendered`;
- `RecoverableParents` includes `rendered`;
- `Rendered` is legal from `running` or `finalizing`;
- PostgreSQL `lockRunningJobAttempts` accepts `finalizing`.

### 7. Render, assembly and publication retries

The segment path already had publication-only retry. The parent path did not:
a publication failure after assembly returned an error without exposing the
durable artifact, so recovery repeated assembly.

The parent path now:

1. keeps the persisted artifact attached to the failure;
2. records `rendered` (not `failed`) when the bytes are durable, via
   `recordParentRetry`;
3. makes a `rendered` parent recoverable and claimable;
4. on re-claim, `durableParentArtifact` finds the storage key and
   `finalizeExisting` republishes/completes **without reading child inputs or
   running `Assemble`**;
5. only a permanent policy failure (`ErrDrivePublicationPermanent`) becomes
   terminal; a failure with no durable bytes leaves the lease to expire.

Pinned by `TestParentFinalizerPublicationFailureRetriesOnlyPublication` and
`TestParentFinalizerSkipsUploadForAnAlreadyPublishedArtifact`. The
cross-backend subtest in §6 pins the queue side.

### 8. Trust and ownership boundaries

`docs/operations/artifact-lifecycle.md` now states the boundary the audit asked
for:

| Fact | Authority |
|------|-----------|
| Job state, lease, ownership | Queue / PostgreSQL |
| Artifact metadata and canonical hash | Queue / PostgreSQL |
| Bytes and their SHA-256 | Worker certification + object store |
| Semantic contract and publication intent | Versioned job payload |
| Local SQLite ledger | Diagnostic mirror, non-authoritative |
| Drive delivery | The component the job's policy names |

The queue completion gate is a **formal** gate: it validates canonical identity,
key/hash agreement, timing agreement and video facts. It does not prove the
object exists. That proof belongs to the worker's upload/certification step,
which is intentionally the only component with the bytes. Tests and docs now
state this instead of implying the queue verifies storage.

## Phase 3 — structural work

### 9. Dependency graph

Measured with `go list`: 63 internal packages in `renderinggen`, 14 in `queue`,
4 in `objectstore`. `overlay` has fan-in 11 and fan-out 13; `processor` has
fan-out 14; `chronon` has fan-in 9; `queue/internal/model` has fan-in 7. Go
rejects import cycles at compile time, and there are no cross-module cycles.
Numbers and method: `MEASUREMENTS.md` §4.

### 10. Complexity and churn

`overlay` remains the hotspot: 617 file touches across 55 commits in the
30-day window, versus `processor` 219/33, `queue/repository` 84/13,
`queue/client` 19/9 and `objectstore/store` 14/5. The top two files are
`semantic_compile.go` (18 touches) and `compiler.go` (16), both in the same
compile pipeline.

Complexity is still high: 304 production functions over cyclomatic 10 and 225
over cognitive 15 with the pinned tools. The worst are
`attachEditorialEntityData` (63/65), `attachEditorialMapCallouts` (61/59),
`(*Document).Admit` (49/95), `ValidateDefinition` (49/60) and
`validateSchemaKeywords` (35/73). Full tables: `MEASUREMENTS.md` §5.

### 11. Decomposition

**No new package was created.** The evidence does not name a boundary:

- `overlay` is a hub (11 importers), so moving a file that owns shared types
  changes importers and tests, not just the file;
- the highest-churn pair is one pipeline split across
  `semantic_compile.go`/`compiler.go`, so splitting files would not reduce
  change amplification;
- `editoriallayers` is already the precedent for a clean extraction
  (`Document`, map-callout geometry); nothing measured here justifies the next
  one;
- 35 production files exceed 500 LOC, but the largest are declaration surfaces
  or parallel repository implementations, where size is not the same as
  responsibility.

What **was** decomposed is the parent finalizer, by responsibility rather than
by line count: `finalize` now delegates claim validation, lease renewal,
durable-artifact resume, publication and retry recording to named helpers.
This is the path the audit identified as a retry-amplification risk, so the
extraction is tied to a behaviour change, not to a complexity target.

### 12. Duplication, dead code, YAGNI

- **YAGNI:** `ResolvePublicationPolicy(declared, jobType)` ignored `jobType`;
  the parameter and its speculative comment are gone, and all callers/tests
  were updated.
- **Dead code:** `make deadcode` found `inkLineBands`, an unused test helper;
  it was deleted. The gate is clean for `renderinggen` and `objectstore`; only
  `queue` keeps the documented cross-module allowlist for client exports the
  worker imports from another module.
- **Duplication:** `dupl -t 120` reports 3 clone groups: two test-only table
  bodies and one flag/output boilerplate pair in the `date-animation` and
  `map-tactical-fill` commands. No production library clone group and no
  duplicated business rule. Details: `MEASUREMENTS.md` §6.

## Phase 4 — prevention

### 13. Profiling — partial

Captured:

- CPU, heap and mutex profiles from the focused parent-finalizer test
  (`-cpuprofile`, `-memprofile`, `-mutexprofile`). The CPU sample was 10 ms
  (GC only), the heap 11.1 MB, the mutex profile 129 µs (runtime unlock only):
  no actionable hotspot, but also no sustained load.
- One real Chronon/Vulkan canary:
  `TestEditorialEntityAttachmentRenderCanary` passed in **9.24 s** on the
  RTX A4000, ~5.5 GiB VRAM.
- Compile-path benchmarks (one iteration; shape only):
  `BenchmarkCompileSemantic` 110.6 ms/op,
  `BenchmarkOverlayCompileSemantic` 5.47 ms/op / 4,464 allocs,
  `BenchmarkPrepareJob` 341 ms/op / 1.44 M allocs.

Not done: a production-load GPU profile, mutex contention under concurrent
claims, or a statistically valid benchmark comparison. No speedup is claimed.

### 14. PostgreSQL queries and indexes — partial

The real-PostgreSQL suite is green (§6). A synthetic `EXPLAIN (ANALYZE,
BUFFERS)` on the exact claim predicate with 21k pending rows and 500 parent/child
rows took **55.4 ms**: sequential scan of 21k claimable rows, hash anti-join
against the 500 children (using `idx_render_jobs_parent_chunk`), then a sort by
`queued_at` and `LIMIT 1`. The planner did **not** choose
`render_jobs_claim_due_idx` at that cardinality.

This is a measured characteristic of a synthetic, all-claimable mix, not a
production plan. The query is O(pending backlog) per claim at this size. A
follow-up should test a partial ordered index for `not_before IS NULL` (or a
`UNION ALL` of the due/not-due branches) against a production-shaped mix before
changing the schema. No migration was added in this campaign; no production
`EXPLAIN` or index-selectivity data exists in this checkout.

### 15. End-to-end throughput and latency — not run

The golden harness (`infra/e2e/run-golden-overlay.sh`) exercises submit → claim
→ materialize → Chronon → store → complete → verify → idempotent replay, but it
requires the native RenderingGen worker and mutates the live queue/objectstore.
On this host the queue is active and the RenderingGen service is inactive;
starting it would let it claim unrelated live jobs, so it was not started.
There is no isolated worker/dataset in this checkout.

Consequently the only end-to-end number recorded is the 9.24 s single canary
from §13. That is a render canary, not throughput: no jobs/second, no p50/p95
claim-to-complete, no retry-cost measurement. No claim is made.

### 16. CI quality gates

The repository already runs hard anti-regression gates in
`.github/workflows/build.yaml`:

- `go vet` in all three modules;
- `deadcode -test` (with the documented queue cross-module allowlist);
- `go test -race` for the module suites;
- the certification-tagged overlay suite;
- the architecture conformance gate (`make conformance`: 3 targets, 0
  baselined).

`make verify` was run locally and passed: gofmt, standalone builds, deadcode,
vet, and the full unit/conformance suite for all three modules. `make
conformance` is clean and `make check-gpu-lanes` reports native=2, native-b=3,
Docker=2, CI=1.

A reproducible `make quality-report` target was added with pinned
`gocyclo v0.6.0`, `gocognit v1.2.0` and `dupl v1.1.0`. It reports the
complexity/duplication baseline rather than pretending a threshold pass.

**Deliberately not added: a failing complexity threshold.** With 304
production functions over cyclomatic 10 and 225 over cognitive 15, a hard gate
would be red on day one; the only ways to land it would be to disable it, to
baseline all 304 entries (a ratchet that permits every existing offender), or to
do a large, unmeasured refactor. The first is dishonest, the second is not a
gate, and the third violates “evidence before optimization”. The next
deliberate step is to pick one measured hotspot (for example
`attachEditorialEntityData` or the `editoriallayers` admission path), reduce it
with its tests, and ratchet the baseline down. Until then the existing hard
gates remain the anti-regression floor.

## Commands run

```text
make verify                     # gofmt, standalone builds, deadcode, vet, unit+conformance: pass
make conformance                # clean (3 targets, 0 baselined)
make check-gpu-lanes            # native=2, native-b=3, Docker=2, CI=1
make deadcode                   # renderinggen clean, objectstore clean, queue allowlisted only

# focused correctness tests
cd renderinggen && go test -count=1 ./internal/processor ./internal/drive
cd queue && go test -count=1 ./internal/service ./internal/server ./internal/repository/memory
cd objectstore && go test -count=1 ./internal/store/...

# real PostgreSQL, no skips allowed
TEST_DATABASE_URL=postgres://…/test_renderinggen?sslmode=disable \
  RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1 \
  go test -count=1 ./internal/migrate/... ./internal/repository/...

# real engine canary
CHRONON_BIN=/usr/local/bin/chronon3d_cli \
  go test -tags certification -run '^TestEditorialEntityAttachmentRenderCanary$' -count=1 -v ./internal/overlay

# measurements
make quality-report
go test -run '^$' -bench . -benchtime=1x ./internal/overlay ./internal/processor
EXPLAIN (ANALYZE, BUFFERS) <claim predicate, 21k synthetic rows>
```

## External / not claimed

1. **No commit or push.** The changes are in the working tree; the repository
   may also contain concurrent edits from another process, which are not
   claimed here.
2. **No production PostgreSQL.** `EXPLAIN` was run on a synthetic 21k-row test
   database, not production data; no index change was made.
3. **No end-to-end throughput.** The native RenderingGen service was inactive;
   starting it would have claimed live jobs.
4. **No sustained-load profile.** CPU/heap/mutex samples are test-scoped; the
   GPU canary is one 9.24 s render.
5. **No CI run from this checkout.** The same commands were run locally; CI
   status needs a push.
6. **No hard complexity gate.** The report and the existing hard gates are
   delivered; the ratchet is the deliberate next step (§16).
