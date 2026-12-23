// retention.go owns the age-based retention of the append-only
// `render_events` ledger.
//
// `render_events` records every lifecycle transition of a job and grew without
// bound: nothing in the queue deleted old rows, and the environment's only
// retention paths covered the PipelineGen SQLite databases. The ledger is
// history, not state (`render_jobs` is the current state), so rows older than
// the retention window are safe to drop.
//
// Deletion is batched so one sweep never holds a long transaction on a live
// queue, and every statement is bounded by the created_at index added in
// migration 033.
package main

import (
	"context"
	"database/sql"
	"time"
)

const (
	// renderEventsRetentionBatch bounds one DELETE, so the prune never builds
	// an unbounded transaction on the queue database.
	renderEventsRetentionBatch = 5000
	// renderEventsRetentionSweep is how often the prune runs while the queue
	// is up. The first sweep runs at startup.
	renderEventsRetentionSweep = 6 * time.Hour
)

// pruneRenderEvents deletes render_events rows created before cutoff in
// batches and returns the total number of deleted rows. It is safe to call
// with a cutoff in the future (deletes nothing).
func pruneRenderEvents(ctx context.Context, db *sql.DB, cutoff time.Time) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		result, err := db.ExecContext(ctx, `
			DELETE FROM render_events
			WHERE id IN (
				SELECT id FROM render_events
				WHERE created_at < $1
				ORDER BY created_at
				LIMIT $2
			)`, cutoff, renderEventsRetentionBatch)
		if err != nil {
			return total, err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < renderEventsRetentionBatch {
			return total, nil
		}
	}
}

// runRenderEventsRetention prunes once at startup and then every
// renderEventsRetentionSweep until the root context is cancelled. A retention
// window <= 0 disables the sweep (an operator can turn it off explicitly).
func runRenderEventsRetention(ctx context.Context, db *sql.DB, olderThan time.Duration, logf func(string, ...any)) {
	if olderThan <= 0 {
		logf("render_events retention disabled (window %s)", olderThan)
		return
	}
	sweep := func() {
		cutoff := time.Now().Add(-olderThan)
		deleted, err := pruneRenderEvents(ctx, db, cutoff)
		if err != nil {
			if ctx.Err() == nil {
				logf("render_events retention failed: %v", err)
			}
			return
		}
		if deleted > 0 {
			logf("render_events retention: deleted %d rows older than %s", deleted, cutoff.Format(time.RFC3339))
		}
	}
	sweep()
	ticker := time.NewTicker(renderEventsRetentionSweep)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logf("render_events retention stopped")
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// pruneByID deletes rows older than cutoff from a table with a bigint primary
// key column named id (processing_metrics), in bounded batches.
func pruneByID(ctx context.Context, db *sql.DB, table string, cutoff time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = renderEventsRetentionBatch
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		res, err := db.ExecContext(ctx, `
			DELETE FROM `+table+`
			WHERE id IN (
				SELECT id FROM `+table+`
				WHERE created_at < $1
				ORDER BY created_at
				LIMIT $2
			)`, cutoff, batch)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < int64(batch) {
			return total, nil
		}
	}
}

// pruneRenderTelemetry deletes render_telemetry rows older than cutoff. The
// table has a composite primary key (job_id, attempt_id), so the batch is
// selected by ctid.
func pruneRenderTelemetry(ctx context.Context, db *sql.DB, cutoff time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = renderEventsRetentionBatch
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		res, err := db.ExecContext(ctx, `
			DELETE FROM render_telemetry
			WHERE ctid IN (
				SELECT ctid FROM render_telemetry
				WHERE created_at < $1
				LIMIT $2
			)`, cutoff, batch)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < int64(batch) {
			return total, nil
		}
	}
}

// runRenderRetention sweeps every append-only render ledger on the queue DB:
// render_events, processing_metrics and render_telemetry. Windows <= 0 disable
// the corresponding sweep. The first pass runs at startup, then every
// renderEventsRetentionSweep.
func runRenderRetention(ctx context.Context, db *sql.DB, renderEventsWindow, processingMetricsWindow, renderTelemetryWindow time.Duration, logf func(string, ...any)) {
	if renderEventsWindow <= 0 && processingMetricsWindow <= 0 && renderTelemetryWindow <= 0 {
		logf("render retention disabled (all windows <= 0)")
		return
	}
	sweep := func() {
		now := time.Now()
		if renderEventsWindow > 0 {
			cutoff := now.Add(-renderEventsWindow)
			deleted, err := pruneRenderEvents(ctx, db, cutoff)
			if err != nil {
				if ctx.Err() == nil {
					logf("render_events retention failed: %v", err)
				}
			} else if deleted > 0 {
				logf("render_events retention: deleted %d rows older than %s", deleted, cutoff.Format(time.RFC3339))
			}
		}
		if processingMetricsWindow > 0 {
			cutoff := now.Add(-processingMetricsWindow)
			deleted, err := pruneByID(ctx, db, "processing_metrics", cutoff, renderEventsRetentionBatch)
			if err != nil {
				if ctx.Err() == nil {
					logf("processing_metrics retention failed: %v", err)
				}
			} else if deleted > 0 {
				logf("processing_metrics retention: deleted %d rows older than %s", deleted, cutoff.Format(time.RFC3339))
			}
		}
		if renderTelemetryWindow > 0 {
			cutoff := now.Add(-renderTelemetryWindow)
			deleted, err := pruneRenderTelemetry(ctx, db, cutoff, renderEventsRetentionBatch)
			if err != nil {
				if ctx.Err() == nil {
					logf("render_telemetry retention failed: %v", err)
				}
			} else if deleted > 0 {
				logf("render_telemetry retention: deleted %d rows older than %s", deleted, cutoff.Format(time.RFC3339))
			}
		}
	}
	sweep()
	ticker := time.NewTicker(renderEventsRetentionSweep)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logf("render retention stopped")
			return
		case <-ticker.C:
			sweep()
		}
	}
}
