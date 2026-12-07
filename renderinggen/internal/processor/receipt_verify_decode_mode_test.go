package processor

import (
	"context"
	"fmt"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
)

// shortArtifactUS and longArtifactUS sit on either side of the measured
// crossover (media.FullDecodeMaxDuration = 10s): the short one is the class the
// ticket measured a complete decode to be both cheaper and stronger for.
const (
	shortArtifactUS = int64(9 * 1_000_000)
	longArtifactUS  = int64(60 * 1_000_000)
)

// TestSampleTierDecodesAShortArtifactOnce pins the RG-LAT-01 full class: for an
// artifact below the crossover the sample tier runs ONE complete decode, never
// the three sampled passes, and never records worker_decode_sampled.
func TestSampleTierDecodesAShortArtifactOnce(t *testing.T) {
	path, _ := writeOutput(t, "rendered bytes")
	writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
	receipt, receiptErr := readReceipt(t, path)

	p, fullCalls, sampleCalls := processorWithStubs(renderVerifySample, nil, nil)
	metrics := map[string]float64{}
	if _, err := p.verifyArtifactReceiptOfDuration(context.Background(), path, receipt, receiptErr, metrics, shortArtifactUS); err != nil {
		t.Fatalf("a short artifact must pass with one complete decode: %v", err)
	}
	if *fullCalls != 1 {
		t.Fatalf("complete decodes = %d, want exactly 1 for the full class", *fullCalls)
	}
	if *sampleCalls != 0 {
		t.Fatalf("sampled passes = %d, want 0 for the full class", *sampleCalls)
	}
	if metrics[metricnames.WorkerDecodeSampled] != 0 {
		t.Fatalf("%s must not be written for the full class: %v", metricnames.WorkerDecodeSampled, metrics)
	}
	if metrics[metricnames.WorkerDecodeVerified] != 1 {
		t.Fatalf("want %s=1, got %v", metricnames.WorkerDecodeVerified, metrics)
	}
	if metrics[metricnames.WorkerDecodeEscalated] != 0 {
		t.Fatalf("the full class never escalates: %v", metrics)
	}
}

// TestSampleTierDecodesALongArtifactSampled pins that the decision moves the
// gate and does not delete one: above the crossover the sampled three-pass gate
// stays the economical choice.
func TestSampleTierDecodesALongArtifactSampled(t *testing.T) {
	path, _ := writeOutput(t, "rendered bytes")
	writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
	receipt, receiptErr := readReceipt(t, path)

	p, fullCalls, sampleCalls := processorWithStubs(renderVerifySample, nil, nil)
	metrics := map[string]float64{}
	if _, err := p.verifyArtifactReceiptOfDuration(context.Background(), path, receipt, receiptErr, metrics, longArtifactUS); err != nil {
		t.Fatalf("a long artifact must pass the sampled gate: %v", err)
	}
	if *sampleCalls != 1 || *fullCalls != 0 {
		t.Fatalf("want 1 sampled pass and 0 complete decodes, got %d/%d", *sampleCalls, *fullCalls)
	}
	if metrics[metricnames.WorkerDecodeSampled] != 1 {
		t.Fatalf("want %s=1, got %v", metricnames.WorkerDecodeSampled, metrics)
	}
}

// TestFullClassRejectionNeedsTheCompleteDecode is the fail-closed half: a
// complete-decode failure on a short artifact rejects it, and no sampled pass
// was ever allowed to produce a verdict.
func TestFullClassRejectionNeedsTheCompleteDecode(t *testing.T) {
	path, _ := writeOutput(t, "rendered bytes")
	writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
	receipt, receiptErr := readReceipt(t, path)

	p, fullCalls, sampleCalls := processorWithStubs(renderVerifySample, fmt.Errorf("ffmpeg: truncated tail"), nil)
	if _, err := p.verifyArtifactReceiptOfDuration(context.Background(), path, receipt, receiptErr, map[string]float64{}, shortArtifactUS); err == nil {
		t.Fatal("a failing complete decode must reject the artifact")
	}
	if *fullCalls != 1 || *sampleCalls != 0 {
		t.Fatalf("want 1 complete decode and 0 sampled passes, got %d/%d", *fullCalls, *sampleCalls)
	}
}
