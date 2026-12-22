// Package workermetrics owns the native GPU worker's Prometheus surface.
//
// Why it exists: the QUEUE exposes /metrics (renderinggen_jobs_pending,
// render_duration_seconds, …) while the WORKER — the process that actually
// spends the GPU time — answered 404 on its admin port. An operator triaging
// "where did the time go" could therefore see how much work was queued and never
// how long the phases inside a render took, which is the one thing the worker
// knows and nobody else does.
//
// The surface is deliberately fed from EXISTING instrumentation instead of a
// second measurement: the processor already reports every phase through
// Options.PhaseHook (processor.recordPhase) and reports every terminal outcome
// through ReportComplete/ReportFailure. This package only carries those
// observations to Prometheus, so nothing is timed twice and no series exists
// here that the pipeline does not really produce. Series that were not wired are
// not declared — an always-empty counter reads as "no failures" to a dashboard
// operator and is worse than its absence.
package workermetrics

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Namespace is the metric prefix. It matches the queue's `renderinggen_` prefix
// so both surfaces can be read with one query family; the subsystem segment keeps
// the worker's series distinguishable from the queue's.
const Namespace = "renderinggen"

// Outcome labels for CountOutcome. They name what the WORKER reported, which is
// per attempt, not per distinct job: the queue owns the job-level lifecycle and
// already counts it (renderinggen_jobs_*), and duplicating that here would give
// two sources for one number.
const (
	OutcomeCompleted = "completed"
	OutcomeFailed    = "failed"
)

// Metrics is the worker's collector set. A nil *Metrics is safe: every method
// tolerates it, so an unwired worker keeps running exactly as it did.
type Metrics struct {
	outcomesTotal  *prometheus.CounterVec
	phaseSecond    *prometheus.HistogramVec
	gpuGapSecond   prometheus.Histogram
	laneWaitSecond prometheus.Histogram
	laneStateSec   *prometheus.CounterVec
	// Daemon lane attestation (ticket RenderingGen #2): configured sockets,
	// sockets that answered the capability handshake healthy, and the GPU
	// lanes those healthy daemons prove (the number actually admitted).
	laneHealthy       prometheus.Gauge
	laneConfigured    prometheus.Gauge
	gpuLanesEffective prometheus.Gauge
	// VS-12: per-lane GPU resource gauges. lane_index is bounded by
	// gpu_lanes (1..6 here); no clip/job id is ever used as a label.
	gpuLaneVRAM      *prometheus.GaugeVec
	gpuLaneSM        *prometheus.GaugeVec
	gpuLaneEncoder   *prometheus.GaugeVec
	gpuLaneDecoder   *prometheus.GaugeVec
	gpuLanePower     *prometheus.GaugeVec
	gpuLaneRenderSec *prometheus.HistogramVec
	registry         *prometheus.Registry
}

// PhaseBuckets covers a phase from ~50 ms to ~2 min. Render phases on the
// measured jobs range from tens of milliseconds (hashing, object-store upload)
// to tens of seconds (GPU render), so a single bucketing that resolves both is
// the point of using a histogram: percentiles aggregate across workers without
// the workers having to agree on a quantile first.
var PhaseBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 20, 30, 60, 120}

// GPUGapBuckets covers the duty-cycle gap between two renders on one worker:
// from sub-millisecond back-to-back pipelining to a minute of idling between
// jobs. The question the series answers is "is the GPU waiting, and on what?",
// so it must resolve both ends of that range.
var GPUGapBuckets = []float64{0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60}

// LaneWaitBuckets covers the prep→GPU rendezvous wait: from an uncontended
// handoff (tens of ms) to a backlogged batch (minutes). The decision "do more
// GPU lanes help" is read off this distribution against render_ms: when p50
// lane wait dominates p50 render, lanes exceed what the Chronon daemon can run
// concurrently and adding lanes only grows the wait.
var LaneWaitBuckets = []float64{0.01, 0.05, 0.1, 0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300, 600}

// New builds the collector set. It uses a dedicated registry rather than the
// process default, so the worker's series cannot be polluted by (or pollute) an
// unrelated package that registers on the default one — and so the exposition
// contains exactly the worker's metrics plus the Go/process collectors.
func New() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		registry: reg,
		outcomesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "job_outcomes_total",
			Help:      "Terminal outcomes the worker reported to the queue (per attempt, not per distinct job).",
		}, []string{"outcome"}),
		phaseSecond: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "phase_duration_seconds",
			Help:      "Wall-clock duration of each pipeline phase, as measured by the processor's phase hook.",
			Buckets:   PhaseBuckets,
		}, []string{"phase"}),
		gpuGapSecond: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "gpu_gap_seconds",
			Help:      "GPU duty-cycle gap between the end of one render and the start of the next on a worker lane, as measured by the processor's gpu_gap_us KPI.",
			Buckets:   GPUGapBuckets,
		}),
		laneWaitSecond: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "lane_wait_seconds",
			Help:      "Prep-to-GPU rendezvous wait per job (gpu_lane_wait_ms): how long a fully prepared job blocked for a free GPU lane. Compare p50 against render_ms before changing gpu_lanes.",
			Buckets:   LaneWaitBuckets,
		}),
		laneStateSec: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "lane_state_seconds_total",
			Help:      "Wall time each GPU lane spent idle (no prepared job), ready (a prepared job was waiting) or rendering. The three states sum to the lane span.",
		}, []string{"state"}),
		laneHealthy: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "daemon_lanes_healthy",
			Help:      "Daemon sockets whose last IPC capability attestation was healthy (Release build, matching build SHA, protocol and requirements satisfied).",
		}),
		laneConfigured: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "daemon_lanes_configured",
			Help:      "Daemon sockets configured for this worker (chronon.socket_paths).",
		}),
		gpuLanesEffective: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: Namespace,
			Subsystem: "worker",
			Name:      "gpu_lanes_effective",
			Help:      "GPU lanes this worker admitted at startup, proven by the healthy daemon attestation (configured lanes reduced when lanes were unavailable).",
		}),
		gpuLaneVRAM: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_memory_bytes",
			Help: "Peak VRAM observed for one GPU render lane (VS-12).",
		}, []string{"lane_index"}),
		gpuLaneSM: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_sm_ratio",
			Help: "p95 SM utilisation for one GPU render lane (VS-12).",
		}, []string{"lane_index"}),
		gpuLaneEncoder: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_encoder_ratio",
			Help: "p95 encoder utilisation for one GPU render lane (VS-12).",
		}, []string{"lane_index"}),
		gpuLaneDecoder: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_decoder_ratio",
			Help: "p95 decoder utilisation for one GPU render lane (VS-12).",
		}, []string{"lane_index"}),
		gpuLanePower: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_power_watts",
			Help: "Median GPU power during one lane's render (VS-12).",
		}, []string{"lane_index"}),
		gpuLaneRenderSec: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: Namespace, Subsystem: "worker", Name: "gpu_lane_render_seconds",
			Help: "Wall time of a render attributed to one GPU lane (VS-12).", Buckets: PhaseBuckets,
		}, []string{"lane_index"}),
	}
	reg.MustRegister(m.outcomesTotal, m.phaseSecond, m.gpuGapSecond, m.laneWaitSecond, m.laneStateSec,
		m.laneHealthy, m.laneConfigured, m.gpuLanesEffective,
		m.gpuLaneVRAM, m.gpuLaneSM, m.gpuLaneEncoder, m.gpuLaneDecoder, m.gpuLanePower, m.gpuLaneRenderSec)
	reg.MustRegister(collectors.NewGoCollector())
	return m
}

// Handler returns the /metrics exposition handler for the worker's admin port.
func (m *Metrics) Handler() http.Handler {
	if m == nil || m.registry == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "metrics are not wired on this worker", http.StatusServiceUnavailable)
		})
	}
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// CountOutcome records one terminal outcome the worker reported. An unknown
// value is folded into one bounded label so a typo cannot mint unbounded series.
func (m *Metrics) CountOutcome(outcome string) {
	if m == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case OutcomeCompleted:
		m.outcomesTotal.WithLabelValues(OutcomeCompleted).Inc()
	case OutcomeFailed:
		m.outcomesTotal.WithLabelValues(OutcomeFailed).Inc()
	default:
		m.outcomesTotal.WithLabelValues("unknown").Inc()
	}
}

// ObservePhase records one phase duration under its canonical stem.
func (m *Metrics) ObservePhase(phase string, d time.Duration) {
	if m == nil {
		return
	}
	phase = strings.TrimSpace(phase)
	if phase == "" {
		return
	}
	m.phaseSecond.WithLabelValues(phase).Observe(d.Seconds())
}

// ObserveGPUGap records one duty-cycle gap. Negative values are clamped to 0:
// the KPI counts "the GPU waited this long between renders", and a negative gap
// (clock skew across lanes) is not a shorter wait, it is no wait.
func (m *Metrics) ObserveGPUGap(gap time.Duration) {
	if m == nil {
		return
	}
	if gap < 0 {
		gap = 0
	}
	m.gpuGapSecond.Observe(gap.Seconds())
}

// ObserveLaneWait records one prep→GPU rendezvous wait. Negative values are
// clamped to 0: a negative wait is clock skew, not a shorter queue.
func (m *Metrics) ObserveLaneWait(wait time.Duration) {
	if m == nil {
		return
	}
	if wait < 0 {
		wait = 0
	}
	m.laneWaitSecond.Observe(wait.Seconds())
}

// ObserveLaneState records one lane state interval. Negative durations are
// clamped to 0; an unknown state is folded into one bounded label so a typo
// cannot mint unbounded series. This is deliberately a counter, not a
// histogram: the three states must sum to the lane span, and quantiles of a
// state that is mostly zero would not answer that question.
func (m *Metrics) ObserveLaneState(state string, d time.Duration) {
	if m == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	switch state {
	case "idle", "ready", "render":
	default:
		state = "unknown"
	}
	m.laneStateSec.WithLabelValues(state).Add(d.Seconds())
}

// LaneWaitHook adapts ObserveLaneWait to processor.Options.LaneWaitHook.
// SetLaneCapacity publishes the daemon lane attestation: configured sockets,
// healthy sockets and the GPU lanes the healthy daemons prove. A worker with
// 2 healthy daemons out of 3 therefore reports gpu_lanes_effective=2, never 3.
func (m *Metrics) SetLaneCapacity(healthy, configured, effective int) {
	if m == nil || m.laneHealthy == nil {
		return
	}
	m.laneHealthy.Set(float64(healthy))
	m.laneConfigured.Set(float64(configured))
	m.gpuLanesEffective.Set(float64(effective))
}

// GPUSample is one VS-12 sample for a single lane. Ratios are 0..1,
// MemoryBytes is the PEAK observed during the render, PowerWatts the median.
type GPUSample struct {
	MemoryBytes int64
	SMRatio     float64
	Encoder     float64
	Decoder     float64
	PowerWatts  float64
	RenderTime  time.Duration
}

// ObserveGPUSample publishes a per-lane resource sample. The caller must use a
// bounded lane index (0..gpu_lanes-1): no high-cardinality label is accepted.
func (m *Metrics) ObserveGPUSample(lane int, s GPUSample) {
	if m == nil || m.gpuLaneVRAM == nil || lane < 0 {
		return
	}
	label := strconv.Itoa(lane)
	m.gpuLaneVRAM.WithLabelValues(label).Set(float64(s.MemoryBytes))
	m.gpuLaneSM.WithLabelValues(label).Set(s.SMRatio)
	m.gpuLaneEncoder.WithLabelValues(label).Set(s.Encoder)
	m.gpuLaneDecoder.WithLabelValues(label).Set(s.Decoder)
	m.gpuLanePower.WithLabelValues(label).Set(s.PowerWatts)
	if s.RenderTime > 0 {
		m.gpuLaneRenderSec.WithLabelValues(label).Observe(s.RenderTime.Seconds())
	}
}

func (m *Metrics) LaneWaitHook() func(wait time.Duration) {
	return func(wait time.Duration) { m.ObserveLaneWait(wait) }
}

// PhaseHook adapts ObservePhase to processor.Options.PhaseHook, so the worker's
// metrics are fed by the pipeline's existing measurement rather than a parallel
// one.
func (m *Metrics) PhaseHook() func(phase string, d time.Duration) {
	return func(phase string, d time.Duration) { m.ObservePhase(phase, d) }
}

// GPUGapHook adapts ObserveGPUGap to processor.Options.GPUGapHook.
func (m *Metrics) GPUGapHook() func(gap time.Duration) {
	return func(gap time.Duration) { m.ObserveGPUGap(gap) }
}

// OutcomeHook adapts CountOutcome to processor.SetJobOutcomeHook.
func (m *Metrics) OutcomeHook() func(outcome string) {
	return func(outcome string) { m.CountOutcome(outcome) }
}
