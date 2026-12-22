package workermetrics

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestObserveGPUSamplePublishesPerLaneSeries(t *testing.T) {
	m := New()
	m.ObserveGPUSample(0, GPUSample{MemoryBytes: 5_900_000_000, SMRatio: 0.37, Encoder: 0.06,
		Decoder: 0.05, PowerWatts: 48, RenderTime: 14 * time.Second})
	if got := testutil.ToFloat64(m.gpuLaneVRAM.WithLabelValues("0")); got != 5_900_000_000 {
		t.Fatalf("gpu_lane_memory_bytes = %v", got)
	}
	if got := testutil.ToFloat64(m.gpuLaneSM.WithLabelValues("0")); got != 0.37 {
		t.Fatalf("gpu_lane_sm_ratio = %v", got)
	}
	if got := testutil.ToFloat64(m.gpuLanePower.WithLabelValues("0")); got != 48 {
		t.Fatalf("gpu_lane_power_watts = %v", got)
	}
	if testutil.CollectAndCount(m.gpuLaneRenderSec) != 1 {
		t.Fatal("render histogram must publish one labelled series")
	}
	// A second lane must not overwrite the first one's sample.
	m.ObserveGPUSample(1, GPUSample{MemoryBytes: 6_100_000_000, SMRatio: 0.35})
	if got := testutil.ToFloat64(m.gpuLaneVRAM.WithLabelValues("0")); got != 5_900_000_000 {
		t.Fatalf("lane 0 was overwritten by lane 1: %v", got)
	}
	if got := testutil.ToFloat64(m.gpuLaneVRAM.WithLabelValues("1")); got != 6_100_000_000 {
		t.Fatalf("lane 1 = %v", got)
	}
}

func TestObserveGPUSampleIgnoresNegativeLane(t *testing.T) {
	m := New()
	m.ObserveGPUSample(-1, GPUSample{MemoryBytes: 1})
	if testutil.CollectAndCount(m.gpuLaneVRAM) != 0 {
		t.Fatal("negative lane index must not create a series")
	}
}
