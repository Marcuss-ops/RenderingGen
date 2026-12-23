-- 036_processing_metrics_retention.sql
-- processing_metrics (~1.5M rows, ~1.2 GB) and render_telemetry had no time
-- index, so the age-based retention prune would seq-scan the whole table.
-- Bounded by the flags -processing-metrics-retention and
-- -render-telemetry-retention in cmd/queued/main.go.
CREATE INDEX IF NOT EXISTS idx_processing_metrics_created_at
    ON processing_metrics (created_at);
CREATE INDEX IF NOT EXISTS idx_render_telemetry_created_at
    ON render_telemetry (created_at);
