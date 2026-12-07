package processor

import (
	"context"
	"errors"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
)

// TestArtifactDecodePassesCountsTheDecodeActuallyRun pins the ledger counter
// RG-LAT-03 asks for: the artifact carries how many decode passes it paid, not
// just who paid them. Zero means Chronon's receipt already proved the decode,
// one is a sampled or complete worker gate, two is a failed sample followed by
// the complete decode (the escalation stays visible in its own metric too).
func TestArtifactDecodePassesCountsTheDecodeActuallyRun(t *testing.T) {
	t.Run("receipt proves the decode: zero passes", func(t *testing.T) {
		path, _ := writeOutput(t, "rendered bytes")
		writeTierReceipt(t, path, chronon.ReceiptVerifyNormal, "pass")
		receipt, receiptErr := readReceipt(t, path)

		p, fullCalls, sampleCalls := processorWithStubs(renderVerifyNormal, nil, nil)
		metrics := map[string]float64{}
		if _, err := p.verifyArtifactReceipt(context.Background(), path, receipt, receiptErr, metrics); err != nil {
			t.Fatalf("verified receipt rejected: %v", err)
		}
		if got := metrics[metricnames.ArtifactDecodePasses]; got != 0 {
			t.Fatalf("%s = %v, want 0 when the receipt proves the decode: %v", metricnames.ArtifactDecodePasses, got, metrics)
		}
		if *fullCalls != 0 || *sampleCalls != 0 {
			t.Fatalf("decode tools ran (full=%d sample=%d) despite a proven receipt", *fullCalls, *sampleCalls)
		}
	})

	t.Run("normal worker full decode: one pass", func(t *testing.T) {
		path, _ := writeOutput(t, "rendered bytes")
		writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
		receipt, receiptErr := readReceipt(t, path)

		p, fullCalls, _ := processorWithStubs(renderVerifyNormal, nil, nil)
		metrics := map[string]float64{}
		if _, err := p.verifyArtifactReceipt(context.Background(), path, receipt, receiptErr, metrics); err != nil {
			t.Fatalf("artifact must pass when the worker decode passes: %v", err)
		}
		if got := metrics[metricnames.ArtifactDecodePasses]; got != 1 {
			t.Fatalf("%s = %v, want 1: %v", metricnames.ArtifactDecodePasses, got, metrics)
		}
		if *fullCalls != 1 {
			t.Fatalf("full decode calls = %d, want exactly 1", *fullCalls)
		}
	})

	t.Run("sample gate passes: one pass", func(t *testing.T) {
		path, _ := writeOutput(t, "rendered bytes")
		writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
		receipt, receiptErr := readReceipt(t, path)

		p, fullCalls, sampleCalls := processorWithStubs(renderVerifySample, nil, nil)
		metrics := map[string]float64{}
		if _, err := p.verifyArtifactReceipt(context.Background(), path, receipt, receiptErr, metrics); err != nil {
			t.Fatalf("artifact must pass when the sampled decode passes: %v", err)
		}
		if got := metrics[metricnames.ArtifactDecodePasses]; got != 1 {
			t.Fatalf("%s = %v, want 1: %v", metricnames.ArtifactDecodePasses, got, metrics)
		}
		if *sampleCalls != 1 || *fullCalls != 0 {
			t.Fatalf("decode calls (sample=%d full=%d), want one sampled pass and no full decode", *sampleCalls, *fullCalls)
		}
	})

	t.Run("failed sample escalates: two passes", func(t *testing.T) {
		path, _ := writeOutput(t, "rendered bytes")
		writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
		receipt, receiptErr := readReceipt(t, path)

		p, fullCalls, sampleCalls := processorWithStubs(renderVerifySample, nil, errors.New("sample failed"))
		metrics := map[string]float64{}
		if _, err := p.verifyArtifactReceipt(context.Background(), path, receipt, receiptErr, metrics); err != nil {
			t.Fatalf("artifact must pass when the escalated full decode passes: %v", err)
		}
		if got := metrics[metricnames.ArtifactDecodePasses]; got != 2 {
			t.Fatalf("%s = %v, want 2 for sample + escalation: %v", metricnames.ArtifactDecodePasses, got, metrics)
		}
		if metrics[metricnames.WorkerDecodeEscalated] != 1 {
			t.Fatalf("escalation must stay visible in %s: %v", metricnames.WorkerDecodeEscalated, metrics)
		}
		if *sampleCalls != 1 || *fullCalls != 1 {
			t.Fatalf("decode calls (sample=%d full=%d), want one of each", *sampleCalls, *fullCalls)
		}
	})

	t.Run("fast promises no decode: no pass metric", func(t *testing.T) {
		path, _ := writeOutput(t, "rendered bytes")
		writeTierReceipt(t, path, chronon.ReceiptVerifyFast, "skip")
		receipt, receiptErr := readReceipt(t, path)

		p, fullCalls, sampleCalls := processorWithStubs(renderVerifyFast, nil, nil)
		metrics := map[string]float64{}
		if _, err := p.verifyArtifactReceipt(context.Background(), path, receipt, receiptErr, metrics); err != nil {
			t.Fatalf("fast policy rejected the artifact: %v", err)
		}
		if _, present := metrics[metricnames.ArtifactDecodePasses]; present {
			t.Fatalf("fast must not claim a decode pass: %v", metrics)
		}
		if *fullCalls != 0 || *sampleCalls != 0 {
			t.Fatalf("fast ran a decode (full=%d sample=%d)", *fullCalls, *sampleCalls)
		}
	})
}
