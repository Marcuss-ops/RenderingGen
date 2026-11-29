# RenderingGen — response to the 29 November architecture audit

**Repository:** `Marcuss-ops/RenderingGen`
**Source branch:** `main` at `20fb555aa528750bbad729a832e1f9310ce2ae77`
**Campaign date:** 29 November 2026
**Input:** the 12-item roadmap (P0–P3) in the 29 November audit.

This record answers each roadmap item with what was **measured or changed in this checkout**,
and separates it from what could not be established here. Nothing is claimed as fixed
because an audit said so.

## Headline

| # | Priority | Item | Status |
|---|----------|------|--------|
| 0 | P0 | Restore CI / resolve the SPS–PPS fingerprint | **Not reproducible locally; hypothesis refuted; hardening applied** |
| 1 | P1 | Centralise the canonical codec identity | **Closed** |
| 2 | P1 | Audit the new editorial compositions | **Closed — 4 findings, all fixed** |
| 3 | P1 | Reduce cyclomatic / cognitive complexity | **Closed — measured reductions, no relocations** |
| 4 | P1 | Verify the four unreachable functions | **Closed — all four deleted** |
| 5 | P1 | Fault injection on the job lifecycle | **Closed** |
| 6 | P2 | Extract pure responsibilities from `overlay` | **Deferred — no evidence-based boundary** |
| 7 | P2 | Knowledge duplication | **Closed — four rules consolidated, `dupl` clean** |
| 8 | P2 | PostgreSQL and index audit | **Partial — real-PG suite green; no EXPLAIN on production data** |
| 9 | P2 | Measure change amplification | **Closed** |
| 10 | P3 | CPU / heap / GC / GPU profiling | **Not run — no measured bottleneck to chase** |
| 11 | P3 | Simplify the test harnesses | **Reviewed — no change justified** |

## 0 — P0: the CI fingerprint failure

**The audit's stated hypothesis does not reproduce.** The claim was that the canonical
avcC (SPS/PPS) identity diverges between the developer toolchain and CI. It does not
diverge between the toolchains that matter:

| Toolchain | libx264 lineage | avcC sha256 for the canonical recipe |
|-----------|-----------------|--------------------------------------|
| Ubuntu 24.04 package (`ffmpeg 6.1.1-3ubuntu5`) — what CI's `apt-get install ffmpeg` provides | Ubuntu libx264 | `7201ce80…aae5a` |
| Static `ffmpeg 7.0.2-static` (this host) | SYS libx264 | `7201ce80…aae5a` |
| `ffmpeg N-129349-g67240ca40f` (current master, 2026-11-28) | current libx264 | `7201ce80…aae5a` |

All three emit the pinned identity. The CI hash named in the audit (`66704437…`) is
therefore **not** explained by encoder drift, and it appears nowhere in the tree: it is
not a checked-in fixture (`Pale-Olive.mp4` → `f9284bed…`, `background.mp4` → `ec276569…`),
not the NVENC allowlist, and not the canonical recipe.

Consequence: the audit's recommendation to make the toolchain reproducible was adopted as
*hardening*, and the recommendation it explicitly warned against — weakening the
fingerprint check — was not taken. The constant is unchanged.

**What was actually wrong, and is now fixed.** `media.Configure` is the seam that lets a
deployment pin an exact `ffmpeg`/`ffprobe`, and it was honoured by the probe, the GOP scan
and the decode gate — but **not** by the canonical encoder, which hardcoded the literal
`"ffmpeg"` twice (`internal/processor/canonical_encode.go`). So configuring a pinned build
changed everything except the one pass that emits the avcC every profile pins. The
previous P0 campaign's "environment is reproducible" claim silently did not cover it.

Now `media.FFmpegBinary()` is exported and used by both canonical call sites, so pinning a
build pins the fingerprint. Guarded by `TestCanonicalEncodeUsesTheConfiguredFFmpegBinary`,
which wraps the real encoder in a marker script and fails if the certified pass ignores it.

**Diagnosability.** A fingerprint rejection now names the encoder that produced the bytes
(`media.ToolchainIdentity`, one `-version` on a fatal path only). Before, a drifted
constant, a changed recipe and a different build all read as the same
`profile X: SPS/PPS fingerprint …` line — which is how this audit reached the wrong
conclusion in the first place. CI also prints the `ffmpeg`/`ffprobe` build in its
preflight step instead of discarding it.

**Honest limit:** CI itself was not re-run; that needs a push. Every command in
`.github/workflows/build.yaml` was executed locally in the same shape (see
"Commands run"), and all of them pass.

## 1 — Canonical codec identity (RG-001)

Confirmed: the same 64-hex literal was declared at `assemblyReadyProfile()` and at
`ProfileVeloxOverlayVideoOnlyV3`. It is now one owner,
`canonicalAssemblyCodecConfigSHA256`, used by both, with the reason stated next to it
(`concat -c copy` writes only the first segment's avcC, so two drifting literals produce an
assembly whose later segments carry a decoder configuration nobody certified).

## 2 — Editorial compositions (RG-003)

Four concrete findings in `semantic_editorial_compositions.go`, each fixed:

1. **The composition-envelope rule was written three times** (summary, map callout,
   entity attachment), each free to drift. Now `validateEditorialEnvelope`, one definition.
2. **The item-window derivation was re-implemented inline** in the map-callout and
   entity-attachment gates, resolving the microsecond and millisecond fields
   *independently*, while `semantic_helpers.go` already owned `itemWindowUS` (which
   resolves them together). The gates now use the compiler's canonical window, so a child
   can no longer be validated against a window no other pass uses.
3. **A second asset-identity authority.** `editoriallayers` had the real rule
   (`VerifiedAsset` / `VerifiedImageAsset`: non-empty id, 64 **hex** digest, image media
   type). The compiler gate spelled it as `len(SHA256) == 64` plus an `image/` prefix test.
   The two disagreed on a 64-character non-hex digest (accepted by the compiler gate) and
   on the bare `image` media type (accepted by the lowering). Both predicates are exported
   and used; `TestVerifiedAssetPredicatesAreTheSingleRule` pins the divergences.
4. **Layout authority was undocumented.** The lowering chooses the summary geometry (it
   must: the wire carries text and timing, not layout), but the ratios were unnamed magic
   numbers while the file's comment claimed the compiler owns layout. The ratios are now
   named constants with the authority stated explicitly.

Deliberate non-change: the callout wire asset does **not** have to repeat `media_type`.
Requiring it would reject plans that are valid today; the type is decided on the verified
parent `asset_ref`, which is where the compiler actually knows it.

## 3 — Complexity (RG-004)

Only redundancy was removed. No condition was relocated to move a number.

| Function | Cyclomatic (audit) | Cyclomatic (now) |
|----------|-------------------|------------------|
| `validateMapPresentationParams` | 44 | **37** |
| `resolveChainSegment` | 36 | **34** |
| `validateMapLODs` | 45 | **42** |
| `applyShapeProceduralParams` | 40 | **39** |
| `validateMapContract` | 35 | **32** |
| `attachEditorialEntityData` | 59 | **57** |
| `attachEditorialMapCallouts` | 50 | **49** |

Three real defects were behind the numbers:

- `validateMapPresentationParams` re-derived the item window inline a third time. It now
  uses `itemWindowUS`; `resolveChainSegment` and `resolveItemEnvelope` did the same and
  were consolidated too.
- Its pin-timing gate tested `start > map || duration > map || start+duration > map`. With
  `start_us >= 0` and `duration_us > 0` enforced immediately above, the first two are
  implied by the third: two conditions could never fire.
- Its certified-key loop iterated a **map literal**, so an item with two unsupported keys
  reported a different first error on every run — a validator whose diagnostic is not
  reproducible. It is now an ordered slice, which also removes a per-call allocation.

`FitImageLayersToSizes` (cognitive 56): the premium frame/mask reconciliation was a
five-level nesting inside the fit loop even though it reconciles *other* layers. It is now
`syncPremiumComponentsToFittedImage`, a named responsibility.

**The two remaining hotspots, and the three terms that were genuinely redundant:**
`attachEditorialEntityData` (59 → **57**) and `attachEditorialMapCallouts` (50 → **49**)
were re-examined condition by condition. Three disjuncts were *implied* by the
conditions next to them, so removing them cannot change any decision or diagnostic:

- `mapEndUS <= mapStartUS` / `parentEndUS <= parentStartUS`: both child-window gates
  above have already rejected `duration_us <= 0` and an overflowing `end_us`, so the
  member is a real interval. If it starts at or after the parent start and ends at or
  before the parent end, the parent end is necessarily after the parent start; an empty
  or inverted parent window is therefore always caught by one of the two containment
  comparisons, with the same error. The separate term could never produce a different
  outcome.
- `parentEntityID == ""` in the entity-identity gate: `member.EntityID` is required
  non-empty immediately above, so an unresolved parent identity can never equal it —
  `parentEntityID != member.EntityID` already rejects that case with the same error.

Everything else in the two functions is load-bearing: each remaining disjunct can fire on
its own input and reports a distinct defect (an unsupported field, a missing pin, a
callout whose choreography does not admit an image, a duplicated attachment, …).
`TestEditorialChildWindowGateCatchesDegenerateParentWindows` pins the implication that
lets the containment comparison stand alone, for both lowerings and for empty and
inverted parent windows.

The same audit was then applied to the next two hotspots, `validateMapLODs` (45 → **42**)
and `applyShapeProceduralParams` (40 → **39**). Four terms were implied by guarantees the
surrounding code already establishes:

- `move.StartZoom < 0` in the camera zoom gate. `validateMapContract` (the only caller)
  has already bounded `m.Zoom` to `[0, maxMapZoom]`, and the basemap binding above ties
  the first LOD's zoom to it. A negative `start_zoom` therefore either differs from the
  first LOD zoom — and is rejected by the equality term with the same error — or equals
  it, in which case the basemap binding has already failed. It can never be the reported
  defect.
- The blank-LOD-licence and invalid-LOD-attribution terms in the provenance gate. The
  basemap licence is proven non-blank and the basemap attribution valid before this gate,
  so a blank LOD licence never equals the basemap licence and an invalid LOD attribution
  never equals a valid one; both reach the same equality terms and the same error. The
  attribution check also stops re-parsing an equal string for every LOD.
- `!finite(c)` in the `corner_radius` loop. `parse4Floats` is the only producer of `cr`
  and it rejects a non-finite component before returning, so the loop's own bound is the
  only rule it needs.

Kept on purpose: `move.EndZoom > 18` is *not* observable through the same argument — when
`end_zoom` equals a last LOD zoom above 18, dropping it would let the LOD loop report a
different error, which is a diagnostic change rather than a redundant term.
`TestCameraMapLODProvenanceIsDecidedByTheBasemapComparison` and
`TestShapeProceduralParamsRejectNonFiniteCornerRadius` pin the implications above.

**`validateMapLODs` determinism, and two dead camera terms.** The two camera field groups
are now iterated as ordered slices instead of map literals, so an item with two bad
endpoints reports the same first error on every run
(`TestCameraMapValidationReportsTheSameFirstErrorEveryRun`). The same pass found two more
dead terms: `finite(start_zoom)` and `finite(end_zoom)` could never be the reported
defect, because the zoom gate above already rejects every non-finite zoom (NaN never
equals a LOD's integer zoom, a NaN end zoom fails the equality term, and ±Inf trips the
bound or the ordering term). The cyclomatic count is unchanged by the slice change: it
removes a defect, not a decision.

The same audit was then applied to `validateMapPresentationParams` (44 → 40 → **37**) and
`validateMapContract` (35 → **32**):

- `strings.TrimSpace(place) == ""` — `isSingleLineVisibleText` already rejects a blank
  `map_place`, so the trim test restated one of its clauses.
- `value == ""` in the certified-key loop — the certified sets are built from
  `mapcatalog.Load` ids, and that loader rejects blank ids, so membership already rejects
  the empty string.
- `count < 1` in `map_group` — `1 <= index <= count` is already stated: with `index >= 1`
  a count below 1 fails `index > count`, and with `index < 1` the earlier clause returns
  this same error.
- `if m.CameraMove != nil && (m.Width < 1 || m.Height < 1)` in `validateMapContract` — a
  strict duplicate of `m.Width <= 0 || m.Height <= 0` earlier in the same function (same
  ints, same message), so the whole statement was unreachable.
- `!finite(p[0]) || !finite(p[1])` in `resolveShapeCanvas` (**15 → 13**) — `parse2Floats`
  already rejects a non-finite component, exactly as `parse4Floats` does for
  `corner_radius`.

Kept on purpose in `validateMapPresentationParams`: the `mapDurationUS > 0` guard in
`map_pin_timing`.
`validateMapPresentationParams` is also called directly with hand-built items and is the
only guard for a zero-length window, so it is not implied by the envelope precondition the
compile path happens to establish.

The new cases in `TestMapPresentationParamsFailClosed` (blank `map_place`, empty certified
value, empty group count) and `TestShapeCanvasRejectsNonFinitePosition` pin the removals.

## 4 — Dead code (RG-005)

`deadcode -test` reported four unreachable exports, all previously allowlisted as
"external contract". Verified by searching this repository **and** the workspace siblings
that build against it:

- `countryflags.Lookup`, `PNG`, `Entries` — no consumer. The recorded reason ("consumed by
  PipelineGen") is false: PipelineGen's renderer is Rust, and the only Go use anywhere is
  `LookupByName` inside RenderingGen itself.
- `motion.RegistryType.ShortPhraseStyles` (and its only user, the `ShortPhraseStyle`
  type) — no consumer; `ShortPhraseStyleIDs` is the projection that is actually used.

All four were deleted, so `make deadcode` for `renderinggen` and `objectstore` is now a
**hard gate with no allowlist at all**; only `queue` keeps one, for the client API the
worker imports from another module. The architecture allowlist lost the matching entries
(a ghost entry is an error there, so the removal is enforced, not merely achieved).

## 5 — Lifecycle fault injection (RG-007)

The boundary is certify → store → ledger → queue-complete, and it cannot be one
transaction. Added `TestLostCompletionAfterPublishKeepsTheArtifactReusable`, which injects
the failure *between* publication and completion on a real object store and asserts:

1. the publication is durable and `artifact_hash == storage_key` (local == store == ledger);
2. a lost `Complete` downgrades to `Rendered` with the artifact attached — never `Fail`,
   never `FailPermanently`, never a phantom completion;
3. the retry completes with **zero** additional renders and **zero** additional L3 writes.

The write count is asserted through a counting backend, not inferred.

The queue side of the same crash is covered by `TestWorkerDeathBetweenPublishAndCompleteLeavesOneLedger`,
which was run here against a real PostgreSQL 16 container, together with the whole
migration/repository suite (`TestLeaseExpiryRequeues`, `TestRenderedThenClaimPublishOnlyThenComplete`,
`TestClaimConcurrentExclusive`, …). Orphan objects are not collected by the worker by
design: the object store is content-addressed and the repo has a separate retention
workflow, so an object without a ledger row is unreachable rather than reusable.

## 6, 10, 11 — Deferred, with reasons

- **Extracting pure responsibilities from `overlay`** (P2). No boundary was proposed by
  the evidence. The package is 101 production files, 1,642 file touches in 90 days,
  fan-in 13, fan-out 13, 882 exports. Those numbers say "watch this", not "split this".
  `mapgeom` remains the precedent for a clean extraction; nothing measured here justifies
  naming the next one.
- **Profiling** (P3). No bottleneck is demonstrated. The prior campaign measured semantic
  compilation at 1.6–4.5 ms per plan and recorded `modernMapPathGeometry` as 48% of
  allocated bytes for a ~4.3 ms operation. Optimising that would trade readability for a
  cost the caller does not observe. No performance claim was made or is made here.
- **Test-harness simplification** (P3). `dupl -t 80` reports **0 clone groups** across
  `internal/overlay` and `internal/processor`, so there is no duplication to simplify.
  Test volume (overlay carries more test than production code) is coverage, not a smell.

## 8 — PostgreSQL

Ran the queue's PostgreSQL-backed suites against `postgres:16` with
`RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1`, so no skip could masquerade as a pass. All green,
including the idempotency-index, claim-exclusivity, lease-expiry and publish-only-retry
cases. **Not done:** `EXPLAIN ANALYZE` against production-shaped data, and index review
under real cardinality — that needs a dataset this checkout does not have. The migration
and query-shape review found no new finding to state.

## 9 — Change amplification

Measured on this branch (90-day window, file touches): `overlay` 1,642, `processor` 637,
`chronon` 261, `motion` 240, `media` 88. Production files: `overlay` 101, `processor` 47,
`chronon` 17, `motion` 11 (`internal` total 259). `overlay`'s churn is 2.6× the next
package, which is the quantitative form of the audit's "God Package" concern — and the
reason it belongs on the review list rather than in a pre-emptive split.

## Commands run

```text
make test-gofmt                      # gofmt: clean
make conformance                     # clean (3 targets, 0 baselined)
make check-gpu-lanes                 # native=2, native-b=3, Docker=2, CI=1
make test-architecture               # ok (49.1s)
make test-module-standalone          # standalone builds: ok
make deadcode                        # renderinggen clean, queue allowlisted, objectstore clean

# renderinggen, exactly as build.yaml runs it
go build ./... && go vet ./...
RENDERINGGEN_SKIP_GPU_E2E=1 go test -race -count=1 $(go list ./... | grep -v '/internal/architecture$')
go test -tags certification -count=1 ./internal/overlay/
go test -count=1 -v -run 'TestGoldenFixturesMatchChecksumManifest|...' ./internal/overlay ./internal/media ./internal/geofeatures
go test -count=1 ./internal/architecture/...

# queue, with a real database (no skips allowed)
TEST_DATABASE_URL=postgres://…@127.0.0.1:55432/renderinggen_test?sslmode=disable \
  RENDERINGGEN_REQUIRE_POSTGRES_TESTS=1 go test -count=1 ./internal/migrate/... ./internal/repository/...

# objectstore
go build ./... && go vet ./... && go test -count=1 ./...

# duplication
dupl -t 80 ./internal/overlay ./internal/processor    # 0 clone groups
```

## External / not claimed

1. **CI was not re-run.** The fingerprint allegation cannot be confirmed or denied from a
   runner log that was not available here; the toolchain experiment above is the evidence
   that it is not encoder drift.
2. **No deployment, no push, no production queue or worker touched.**
3. The architecture scanner resolves the repository root through the working directory, so
   running the suite from a **symlinked** checkout reports "no Go files" and fails two
   conformance self-tests. Running from the real path passes. This is local-workflow
   friction, not a gate defect, and was not changed.
