package service

import (
	"fmt"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
	"strings"
)

// validateArtifact is the queue-side completion gate. A worker may only move
// a job to completed after it has published a verifiable artifact reference;
// an empty payload would create a completed job with no durable output.
//
// The gate is deliberately formal: the queue cannot read the object store, so
// it cannot prove the bytes exist. What it CAN prove is that the reference is
// well-formed for a content-addressed store — a canonical lowercase SHA-256,
// and a storage key that IS that address. The worker that holds the lease is
// the certifier of the bytes; that trust boundary is explicit in
// docs/operations/artifact-lifecycle.md and pinned end-to-end by the parent
// finalization tests. A key that does not name its own hash is not a reference
// any consumer can resolve.
func validateArtifact(artifact model.Artifact) error {
	if strings.TrimSpace(artifact.StorageKey) == "" {
		return fmt.Errorf("artifact storage_key is required")
	}
	if strings.TrimSpace(artifact.ArtifactHash) == "" {
		return fmt.Errorf("artifact sha256 is required")
	}
	if !canonicalSHA256(artifact.ArtifactHash) {
		return fmt.Errorf("artifact sha256 must be 64 lowercase hex characters, got %q", artifact.ArtifactHash)
	}
	if artifact.StorageKey != artifact.ArtifactHash {
		return fmt.Errorf("artifact storage_key must equal its sha256 content address: %q != %q", artifact.StorageKey, artifact.ArtifactHash)
	}
	if artifact.ChrononTimingStorageKey != "" || artifact.ChrononTimingSHA256 != "" {
		if !canonicalSHA256(artifact.ChrononTimingStorageKey) || !canonicalSHA256(artifact.ChrononTimingSHA256) {
			return fmt.Errorf("artifact chronon_timing references must be lowercase sha256 content addresses")
		}
		if artifact.ChrononTimingStorageKey != artifact.ChrononTimingSHA256 {
			return fmt.Errorf("artifact chronon_timing_storage_key must equal chronon_timing_sha256: %q != %q", artifact.ChrononTimingStorageKey, artifact.ChrononTimingSHA256)
		}
	}
	if artifact.SizeBytes <= 0 {
		return fmt.Errorf("artifact size_bytes must be positive")
	}
	if strings.TrimSpace(artifact.ContentType) == "" {
		return fmt.Errorf("artifact content_type is required")
	}
	// A worker that reports success with a zero-frame or zero-duration video
	// has not produced a publishable artifact. Reject it at the completion
	// gate instead of recording a SUCCEEDED job with unusable output.
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(artifact.ContentType)), "video/") {
		if artifact.FrameCount <= 0 {
			return fmt.Errorf("artifact frame_count must be positive for video output")
		}
		if artifact.DurationUS <= 0 {
			return fmt.Errorf("artifact duration_us must be positive for video output")
		}
	}
	return nil
}

// canonicalSHA256 is the storage contract's address spelling, not a general
// hash validator: the object store only resolves lowercase hexadecimal keys.
func canonicalSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
