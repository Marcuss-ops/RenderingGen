package processor

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/hashio"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/workerlog"
)

func artifactFromFile(path string) (queue.Artifact, error) {
	file, err := os.Open(path)
	if err != nil {
		return queue.Artifact{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return queue.Artifact{}, err
	}
	hash, _, err := hashio.Reader(file)
	if err != nil {
		return queue.Artifact{}, err
	}
	return queue.Artifact{Kind: "parent", StorageKey: hash, ArtifactHash: hash, ContentType: "video/mp4", SizeBytes: info.Size()}, nil
}

func parentArtifactFromIdentity(hash string, size int64) queue.Artifact {
	return queue.Artifact{Kind: "parent", StorageKey: hash, ArtifactHash: hash, ContentType: "video/mp4", SizeBytes: size}
}

// persistParentArtifact publishes the assembled parent in one pass when the
// store supports streaming staging, and falls back to the classic hash-then-PUT
// path when it does not. The staged path is an optimization on top of the same
// content-addressing contract: the store verifies the address, and the returned
// size is checked against the stat the upload started from.
//
// A nil store is a hard failure, never a silent success. Returning artifact
// metadata without publishing the bytes would let the queue record a parent
// that no consumer can fetch — the exact false-success shape this path exists
// to prevent. Production always wires a store; the guard keeps a future
// misconfiguration from turning into a completed-but-missing artifact.
func persistParentArtifact(ctx context.Context, store *storage.Client, jobID, path string) (queue.Artifact, error) {
	if store == nil {
		return queue.Artifact{}, fmt.Errorf("parent artifact: object store is required to persist %s", jobID)
	}
	hash, size, err := store.PutStagedFile(ctx, stagingSessionID("parent:"+jobID), path)
	if err == nil {
		return parentArtifactFromIdentity(hash, size), nil
	}
	if !errors.Is(err, storage.ErrStagingUnsupported) {
		workerlog.ByJobID(jobID).Warnf("parent staged upload failed; falling back to hash-then-PUT: %v", err)
	}
	artifact, err := artifactFromFile(path)
	if err != nil {
		return queue.Artifact{}, err
	}
	// artifactFromFile already hashed this exact immutable file. PutFile would
	// read and hash the whole parent MP4 a second time before uploading it;
	// PutReaderFile streams the verified bytes once and keeps L2 warm.
	if err := store.PutReaderFile(ctx, artifact.ArtifactHash, path); err != nil {
		return queue.Artifact{}, err
	}
	return artifact, nil
}
