# Artifact lifecycle, orphans and garbage collection

This document is the operational contract for objects in the object store. It
describes the states an artifact passes through, who writes each one, what may
consume it, and how unreferenced bytes are collected.

## States

| State | Bytes | Ledger row | Who writes it | Consumable? |
|---|---|---|---|---|
| `staged` | uploaded by the streaming path while the render finishes | no | `renderinggen` (`stagedUpload`) | **no** |
| `verified` | present; hash, segments and composition policy accepted | no | `renderinggen/internal/processor` (`storeArtifact`) | **no** |
| `ledgered` | present | yes (`render_artifacts`) | Queue `Complete` called by the worker finalizer | **yes** |
| `orphan` | present | **no** | any crash/failure between `verified` and `ledgered` | **no** |

The only condition that makes an artifact consumable is the ledger row. The
content address says *what the bytes are*, never *that they were certified for
a job*: two jobs with identical bytes share an address, but only the job with a
ledger row owns the result.

### What the queue completion gate proves — and what it does not

The queue cannot read object storage, so `Complete`/`Rendered` validate the
reference **formally**:

- `artifact_hash` is a canonical lowercase SHA-256;
- `storage_key` *is* that address (the store is content-addressed);
- the raw-timing sidecar key and hash name the same address;
- a video output carries a positive `frame_count` and `duration_us`.

This rejects a reference no consumer could resolve. It does **not** prove the
bytes exist or match the hash — that proof belongs to the worker holding the
lease, which computes the hash, uploads the bytes, and verifies what it can
(store address verification, and for Drive the provider-reported size + MD5).
The queue is the authoritative **ledger of that claim**, not a second byte
verifier. The boundary is intentional; `TestParentFinalizerStoresPublishesAndCompletes`
and the repository conformance suite exercise the worker-to-ledger shape end to
end.

### Order inside `storeArtifact`

1. `resolveStoreIdentity` — staged digest, receipt identity, or a direct hash;
2. `attachBatchSegments` — may reject;
3. `ingestChrononTelemetry` — may reject;
4. `preserveRawTimingSidecar` — best effort;
5. `publishArtifactBytes` — installs the bytes (skipped when staging already did);
6. `recordArtifact` — best-effort worker-local mirror;
7. the caller writes the queue ledger row (`queue.Complete`).

The certification gates (steps 2–4) run before publication, so a job rejected
by certification never reaches the store unless it used streaming staging. A
staged upload is the only case where bytes arrive before step 5; it is safe
because step 7 is still the only consumption gate. The local mirror is written
after publication and is diagnostic only; a mirror write failure is
non-fatal.

### Failures and what they leave

| Failure | Bytes | Ledger | Job | Retry |
|---|---|---|---|---|
| composition/segment/telemetry rejected | none (staged upload is aborted by `FinalizeJob`) | none | failed | new attempt, new bytes |
| publication failed | none or a partial staging file | none | failed | hash-then-PUT fallback or new attempt |
| worker-local mirror write failed | present | queue completion proceeds | can complete | metric records the mirror failure |
| `queue.Complete` failed after publication | present | none | not `COMPLETED` | object is an orphan until the retry reuses the address |

A retry that publishes the same bytes reuses the same address; the row is then
written against the same object. An orphan is therefore not "a broken object",
only an object with no owner *yet*.

## Garbage collection

The object store is a CAS and cannot know which addresses the ledger still
owns. Collection is reference-driven:

1. **Export the referenced addresses from the queue ledger (read-only).**
   Both the clip and the raw-timing sidecar are references; exporting only the
   clip would collect a sidecar the row still points at.

   ```sh
   cd queue
   DATABASE_URL='postgres://…/renderinggen?sslmode=disable' \
     go run ./cmd/artifact-keys -scope ledger -out /var/tmp/referenced-keys.txt
   ```

   `-scope ledger` is the complete reference set and the default. `-scope
   renderinggen` exports only `render_artifacts` and is a diagnostic view; it
   must never feed the retention gate, because the object store is shared by
   the media catalog, the render caches and the text tracks.

   The command lives in the `queue` module, not `renderinggen`. It writes
   atomically (temporary file + `rename`) and keeps the previous generation as
   `referenced-keys.txt.prev`; a failed export leaves the current set untouched.
   [`infra/systemd/renderinggen-artifact-keys.timer`](../../infra/systemd/renderinggen-artifact-keys.timer)
   refreshes it every 30m, inside the default 1h protection window (ticket
   [`RG-AUD-10`](../tickets/render-audit-2026-12-03/10-EXPORT-RIFERIMENTI-SCHEDULATO.md)).

2. **Dry run the store.** The default is a dry run; the report names every
   unreferenced object and the reason.

   ```sh
   objectstore -gc \
     -data-dir /var/lib/objectstore \
     -referenced /var/tmp/referenced-keys.txt \
     -min-age 24h
   ```

   Log lines: `gc scan: … orphans=N orphan-bytes=B …`,
   `GC ORPHAN key=… path=… bytes=… modified=… reason=…`,
   `GC STAGING path=…`.

3. **Delete only after reviewing the report.**

   ```sh
   objectstore -gc -delete -min-age 24h \
     -data-dir /var/lib/objectstore \
     -referenced /var/tmp/referenced-keys.txt
   ```

`-min-age` protects an object whose publication is still in flight: the export
is a snapshot, and a worker may have installed the bytes after it. 24h is the
shipped default; raise it if render retries can take longer.

`-gc` refuses a stale export as well: `-referenced-max-age` (default `-min-age`)
makes an older file a fatal error before any deletion, because a ledger row
written after the snapshot owns an object this set cannot protect. The `gc scan:`
line logs `referenced-age=` next to it, so the report always names the freshness
of the set it was computed from. `-min-age 0` requires an explicit
`-referenced-max-age`: with no age window a stale export is indistinguishable
from a fresh one.

### Safety rules

- An address in the reference file is **never** deleted, whatever its age.
- `-gc` and the automatic sweep share the same `Pinned` contract: an address in
  `OBJECTSTORE_PINNED_KEYS` or `OBJECTSTORE_PINNED_FILE` is never deleted, even
  when no ledger row names it. Pinned shared assets (the canonical fonts) are
  not garbage merely because they are unreferenced.
- The store refuses to run with an empty reference set: an empty export is a
  misconfiguration, not a policy to delete everything.
- The store refuses to run with a **stale** reference set: an old snapshot is
  not a set of references. Check `stat -c %y <export>` (or the
  `referenced_export_age_seconds` log field) before any `-gc -delete` or
  age/LRU sweep; refresh with `queue/cmd/artifact-keys` if it is older than the
  protection window.
- A non-canonical ledger key is reported and skipped by the export; it cannot
  address an object.
- A non-canonical filename or a misplaced shard directory is collected like an
  orphan: no reader can ever resolve it.
- Interrupted uploads (`.object-*`) follow the same age rule and are reported
  separately.
- `-gc` never serves traffic; run it from a maintenance job, not on the live
  process.

### Automatic TTL/LRU sweeps

The objectstore process can run an opt-in age/LRU sweep
(`OBJECTSTORE_MAX_AGE`, `OBJECTSTORE_MAX_BYTES`). It is **reference-gated**, not
a pure TTL: `OBJECTSTORE_REFERENCED` must name the same ledger export used by
`-gc`, and a sweep without it is refused (`ErrEmptyReferenceSet`). Every pass
reloads the file; an address in it is never deleted, whatever its age or the
volume pressure. If the file is unavailable, the pass is skipped and logged.
`OBJECTSTORE_PINNED_KEYS` / `OBJECTSTORE_PINNED_FILE` protect shared assets
that outlive a single job (the canonical fonts are the measured case). Neither
age nor recency is ownership: a TTL alone is not a safety guarantee.

The export itself must be fresh. `OBJECTSTORE_REFERENCED_MAX_AGE` (default: the
tighter of `OBJECTSTORE_MAX_AGE` and `OBJECTSTORE_SWEEP_PROTECT_AGE`, 1h shipped)
makes a pass whose export is older log `referenced_export_age_seconds` and
**refuse**, deleting nothing. The age is logged at startup and on every pass,
including skipped and refused ones; install
`infra/systemd/renderinggen-artifact-keys.timer` (30m) to keep it inside the
window.

### Suggested cadence

Run the export + dry run daily and keep the log; delete weekly after review.
The orphan count and byte count in the `gc scan:` line are the observable
metric — a jump means publications are failing between "verified" and
"ledgered", which is worth investigating before it becomes a disk alert.
Refresh `OBJECTSTORE_REFERENCED` at least once per `-min-age` / `ProtectAge`
window; a stale export can only protect fewer objects, so it must be younger
than the protection window to be safe. The shipped
`renderinggen-artifact-keys.timer` runs every 30m; both the sweeper and `-gc`
refuse an export older than their window instead of deleting on it, so a stopped
timer degrades to "no collection". Freshness and completeness are two separate
gates: the wrapper fails closed when a source (PostgreSQL or the PipelineGen
SQLite ledgers) is unreadable, and the store refuses an empty or stale export.

## Manual recovery

- **Missing sidecar referenced by a job**: re-render the job; the sidecar is
  best effort and its absence is not corruption.
- **Object present but job not `COMPLETED`**: do not "repair" the ledger by
  hand. Let the lease expire or fail the job; a re-render reuses the address.
- **Integrity violation** (`objectstore -verify-all`): the bytes contradict
  their address. Re-publish from the producer; never edit bytes in place.
