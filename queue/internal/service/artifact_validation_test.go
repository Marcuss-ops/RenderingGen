package service

import (
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
)

const testArtifactSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestValidateArtifactRequiresAllPublicationFields(t *testing.T) {
	valid := model.Artifact{
		StorageKey:   testArtifactSHA,
		ArtifactHash: testArtifactSHA,
		SizeBytes:    42,
		ContentType:  "video/mp4",
		FrameCount:   150,
		DurationUS:   5_000_000,
	}
	tests := []struct {
		name     string
		artifact model.Artifact
		wantErr  string
	}{
		{name: "missing storage key", artifact: model.Artifact{ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "storage_key"},
		{name: "blank storage key", artifact: model.Artifact{StorageKey: " \t", ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "storage_key"},
		{name: "missing hash", artifact: model.Artifact{StorageKey: valid.StorageKey, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "sha256"},
		{name: "blank hash", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: " \n", SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "sha256"},
		{name: "non-canonical hash", artifact: model.Artifact{StorageKey: "sha", ArtifactHash: "sha", SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "sha256"},
		{name: "uppercase hash", artifact: model.Artifact{StorageKey: strings.ToUpper(valid.ArtifactHash), ArtifactHash: strings.ToUpper(valid.ArtifactHash), SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "sha256"},
		{name: "storage key is not the content address", artifact: model.Artifact{StorageKey: "overlay/2026/08/job/overlay.mp4", ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "storage_key"},
		{name: "timing key is not its address", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, ChrononTimingStorageKey: strings.Repeat("c", 64), ChrononTimingSHA256: strings.Repeat("d", 64), SizeBytes: valid.SizeBytes, ContentType: valid.ContentType}, wantErr: "chronon_timing_storage_key"},
		{name: "zero size", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, ContentType: valid.ContentType}, wantErr: "size_bytes"},
		{name: "negative size", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, SizeBytes: -1, ContentType: valid.ContentType}, wantErr: "size_bytes"},
		{name: "missing content type", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes}, wantErr: "content_type"},
		{name: "blank content type", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: "  "}, wantErr: "content_type"},
		{name: "zero frames", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType, DurationUS: valid.DurationUS}, wantErr: "frame_count"},
		{name: "zero duration", artifact: model.Artifact{StorageKey: valid.StorageKey, ArtifactHash: valid.ArtifactHash, SizeBytes: valid.SizeBytes, ContentType: valid.ContentType, FrameCount: valid.FrameCount}, wantErr: "duration_us"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateArtifact(test.artifact)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("validateArtifact error = %v, want message containing %q", err, test.wantErr)
			}
		})
	}
	if err := validateArtifact(valid); err != nil {
		t.Fatalf("complete artifact rejected: %v", err)
	}
}
