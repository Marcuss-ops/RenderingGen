package processor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/chronon"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/drive"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/metricnames"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/queue"
	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/storage"
)

type finalizerQueue struct {
	children  []*queue.Job
	claimed   bool
	claims    int
	completed *queue.Artifact
	// claimResult, when set, is the claimed parent job returned by the claim
	// (carrying the anchor's RenderPlan — the audio-aware assembly input).
	claimResult *queue.Job
	// rendered is the durable artifact a failed publication leaves for the
	// publication-only retry; the second claim returns it on the parent job.
	rendered        *queue.Artifact
	renderedReason  string
	permanentFailed string
	// events records the protocol order — every child-family read and the
	// claim — so a test can assert how many reads the completion path costs and
	// that the claim sits between them.
	events []string
	// renewErrMu guards the scripted renewal failures used by the lease
	// renewal test (the renewer runs in a background goroutine).
	renewErrMu sync.Mutex
	renewErrs  []error
	renewCalls int
}

func (q *finalizerQueue) Children(context.Context, string) ([]*queue.Job, error) {
	q.events = append(q.events, "children")
	return q.children, nil
}
func (q *finalizerQueue) ClaimFinalization(context.Context, string) (*queue.Job, bool, error) {
	q.events = append(q.events, "claim")
	q.claims++
	if q.claims == 1 {
		q.claimed = true
		if q.claimResult != nil {
			return q.claimResult, true, nil
		}
		return &queue.Job{ID: "parent", Lease: time.Hour}, true, nil
	}
	if q.rendered == nil {
		return nil, false, nil
	}
	job := &queue.Job{ID: "parent", Lease: time.Hour, Artifact: q.rendered}
	if q.claimResult != nil {
		job.PublicationPolicy = q.claimResult.PublicationPolicy
		job.JobType = q.claimResult.JobType
		// The real queue row keeps the anchor plan across claims; without it a
		// resumed parent would lose the certified frame count.
		job.RenderPlan = q.claimResult.RenderPlan
	}
	return job, true, nil
}
func (q *finalizerQueue) Renew(context.Context, string, int64) error {
	q.renewErrMu.Lock()
	defer q.renewErrMu.Unlock()
	q.renewCalls++
	if len(q.renewErrs) == 0 {
		return nil
	}
	err := q.renewErrs[0]
	q.renewErrs = q.renewErrs[1:]
	return err
}

func (q *finalizerQueue) renewCount() int {
	q.renewErrMu.Lock()
	defer q.renewErrMu.Unlock()
	return q.renewCalls
}
func (q *finalizerQueue) Complete(_ context.Context, _ string, _ int64, artifact queue.Artifact) error {
	q.completed = &artifact
	return nil
}
func (q *finalizerQueue) Rendered(_ context.Context, _ string, _ int64, reason string, artifact queue.Artifact) error {
	q.rendered = &artifact
	q.renderedReason = reason
	return nil
}
func (q *finalizerQueue) FailPermanently(_ context.Context, _ string, _ int64, reason string) error {
	q.permanentFailed = reason
	return nil
}

// copySafeChunkArtifact mirrors what the production lane certifies on a
// completed chunk: the structural probe ran (a job carrying a FrameRange is
// always probed) and the copy-safety facts are proven.
func copySafeChunkArtifact(storageKey string) *queue.Artifact {
	return &queue.Artifact{StorageKey: storageKey, CopyEligible: true, ClosedGOP: true, FirstFrameKeyframe: true}
}

type finalizerAssembler struct{}

func (finalizerAssembler) Assemble(_ context.Context, req chronon.AssembleRequest) error {
	out, err := os.Create(req.Output)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, input := range req.Inputs {
		in, err := os.Open(input)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			in.Close()
			return err
		}
		in.Close()
	}
	return nil
}

// TestParentFinalizerRefusesToFinalizeWithoutStore pins the fail-closed
// persistence contract: a finalizer with no object store cannot publish the
// assembled parent, so it must refuse before claiming the family. Returning
// artifact metadata without uploading the bytes would complete a parent no
// consumer can fetch.
func TestParentFinalizerRefusesToFinalizeWithoutStore(t *testing.T) {
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children}
	f := NewParentFinalizer(q, nil, finalizerAssembler{}, nil, "worker", t.TempDir())
	finalized, artifact, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err == nil || finalized {
		t.Fatalf("finalized=%t artifact=%+v err=%v, want a refusal without a store", finalized, artifact, err)
	}
	if q.claimed {
		t.Fatal("the parent must not be claimed when the finalizer cannot persist it")
	}
}

// TestParentLeaseRenewalRetriesTransientFailures pins that a single queue blip
// does not abort a long parent finalization: the renewal is retried with the
// shared policy and the work context stays alive.
func TestParentLeaseRenewalRetriesTransientFailures(t *testing.T) {
	q := &finalizerQueue{renewErrs: []error{errors.New("blip 1"), errors.New("blip 2")}}
	f := NewParentFinalizer(q, nil, nil, nil, "worker", t.TempDir())
	f.leaseRenewBackoff = time.Millisecond
	job := &queue.Job{ID: "parent", Lease: 40 * time.Millisecond, LeaseGeneration: 1}
	workCtx, stop := f.startParentLeaseRenewal(context.Background(), "parent", job)
	defer stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && q.renewCount() < 3 {
		time.Sleep(2 * time.Millisecond)
	}
	if got := q.renewCount(); got < 3 {
		t.Fatalf("renew calls = %d, want at least 3 (two retries then success)", got)
	}
	if workCtx.Err() != nil {
		t.Fatalf("work context canceled after transient renew failures: %v", workCtx.Err())
	}
}

// stubParentProbe supplies certified facts for the synthetic "A"+"B" files the
// finalizer tests assemble; production uses media.ProbeFile.
func stubParentProbe(f *ParentFinalizer) {
	f.probeFile = func(context.Context, string, int) (media.ProbeResult, error) {
		return media.ProbeResult{
			Container: "mp4", DurationUS: 666_667, Width: 1920, Height: 1080,
			FPSNum: 30, FPSDen: 1, FrameCount: 20, HasVideo: true, VideoStreams: 1,
			VideoCodec: "h264", CodecProfile: "high", PixelFormat: "yuv420p",
			FirstFrameKeyframe: true, ClosedGOP: true,
		}, nil
	}
}

// TestParentFinalizerRefusesUncertifiedParent pins the fail-closed probe: an
// assembled parent whose structural facts cannot be certified must not complete.
func TestParentFinalizerRefusesUncertifiedParent(t *testing.T) {
	q, store, _, _ := audioAwareFamily(t, false)
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	f.probeFile = func(context.Context, string, int) (media.ProbeResult, error) {
		return media.ProbeResult{}, errors.New("ffprobe unavailable")
	}
	finalized, _, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err == nil || finalized {
		t.Fatalf("finalized=%t err=%v, want a refusal when the parent cannot be certified", finalized, err)
	}
	if q.completed != nil {
		t.Fatalf("an uncertified parent was completed: %+v", q.completed)
	}
}

func TestParentFinalizerStoresPublishesAndCompletes(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	if err := store.Put(ctx, "chunk-a", []byte("A")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "chunk-b", []byte("B")); err != nil {
		t.Fatal(err)
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{
		ID: "parent", Lease: time.Hour, PublicationPolicy: string(PublicationObjectStoreAndDrive),
	}}
	driveDir := t.TempDir()
	f := NewParentFinalizer(q, store, finalizerAssembler{}, drive.NewMock(driveDir, 0), "worker", t.TempDir())
	stubParentProbe(f)
	finalized, artifact, err := f.Finalize(ctx, "parent", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !finalized || q.completed == nil {
		t.Fatalf("finalized=%t completed=%+v", finalized, q.completed)
	}
	if artifact.StorageKey == "" || artifact.DriveFileID == "" || artifact.SizeBytes != 2 {
		t.Fatalf("artifact=%+v", artifact)
	}
	// The queue's completion gate requires positive video facts; the parent
	// must carry the same certified probe a rendered segment does.
	if artifact.FrameCount != 20 || artifact.DurationUS <= 0 || artifact.Width != 1920 || artifact.Height != 1080 {
		t.Fatalf("parent lacks certified video facts: %+v", artifact)
	}
	if _, err := os.Stat(filepath.Join(driveDir, artifact.ArtifactHash)); err != nil {
		t.Fatalf("published output missing: %v", err)
	}
}

// TestParentFinalizerHonorsStoreOnlyPolicy pins the single publication
// authority: a parent whose job declares the default store-only policy is not
// uploaded even when the worker holds a Drive publisher. The configured
// capability is technology, not intent.
func TestParentFinalizerHonorsStoreOnlyPolicy(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	for _, key := range []string{"chunk-a", "chunk-b"} {
		if err := store.Put(ctx, key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{ID: "parent", Lease: time.Hour}}
	driveDir := t.TempDir()
	f := NewParentFinalizer(q, store, finalizerAssembler{}, drive.NewMock(driveDir, 0), "worker", t.TempDir())
	stubParentProbe(f)
	finalized, artifact, err := f.Finalize(ctx, "parent", 0, 20)
	if err != nil || !finalized {
		t.Fatalf("finalized=%t err=%v", finalized, err)
	}
	if artifact.DriveFileID != "" || artifact.DriveLink != "" {
		t.Fatalf("store-only parent reached Drive: %+v", artifact)
	}
	if artifact.Metrics[metricnames.PublicationDriveSkippedPolicy] != 1 {
		t.Fatalf("store-only skip not recorded: %v", artifact.Metrics)
	}
	entries, err := os.ReadDir(driveDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("store-only parent uploaded %d Drive entries", len(entries))
	}
}

// TestParentFinalizerFailsPermanentlyWhenDriveIsRequiredButAbsent pins the
// other half of the policy: explicit Drive intent without the capability is a
// configuration failure, never a silent store-only completion.
func TestParentFinalizerFailsPermanentlyWhenDriveIsRequiredButAbsent(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	for _, key := range []string{"chunk-a", "chunk-b"} {
		if err := store.Put(ctx, key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{
		ID: "parent", Lease: time.Hour, PublicationPolicy: string(PublicationObjectStoreAndDrive),
	}}
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	stubParentProbe(f)
	finalized, _, err := f.Finalize(ctx, "parent", 0, 20)
	if finalized || !errors.Is(err, ErrDrivePublicationPermanent) {
		t.Fatalf("finalized=%t err=%v, want ErrDrivePublicationPermanent", finalized, err)
	}
	if q.completed != nil {
		t.Fatalf("parent completed without its required publisher: %+v", q.completed)
	}
	if q.permanentFailed == "" {
		t.Fatal("a permanent configuration failure must terminalize the parent, not leave it retrying forever")
	}
	if q.rendered != nil {
		t.Fatal("a permanent failure must not become a publication-only retry")
	}
}

// TestParentFinalizerPublicationFailureRetriesOnlyPublication pins the retry
// split: a failed Drive upload leaves the assembled parent RENDERED with its
// durable artifact, and the next claim publishes that artifact without reading
// child inputs or re-running the assembler.
func TestParentFinalizerPublicationFailureRetriesOnlyPublication(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	for _, key := range []string{"chunk-a", "chunk-b"} {
		if err := store.Put(ctx, key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{
		ID: "parent", Lease: time.Hour, PublicationPolicy: string(PublicationObjectStoreAndDrive),
	}}
	rec := &recordingAssembler{}
	f := NewParentFinalizer(q, store, rec, drive.NewMock(t.TempDir(), 1), "worker", t.TempDir())
	stubParentProbe(f)

	finalized, artifact, err := f.Finalize(ctx, "parent", 0, 20)
	if err == nil || finalized {
		t.Fatalf("first publication must fail: finalized=%t err=%v", finalized, err)
	}
	if q.completed != nil {
		t.Fatalf("parent completed despite a failed required upload: %+v", q.completed)
	}
	if q.rendered == nil || q.rendered.StorageKey != artifact.StorageKey {
		t.Fatalf("durable artifact was not recorded for retry: rendered=%+v artifact=%+v", q.rendered, artifact)
	}
	if q.rendered.FrameCount != 20 || q.rendered.DurationUS <= 0 {
		t.Fatalf("retry artifact lacks the certified video facts: %+v", q.rendered)
	}
	if len(rec.got) != 1 {
		t.Fatalf("assembler calls after first attempt = %d, want 1", len(rec.got))
	}

	finalized, artifact, err = f.Finalize(ctx, "parent", 0, 20)
	if err != nil || !finalized {
		t.Fatalf("publication retry: finalized=%t err=%v", finalized, err)
	}
	if q.completed == nil || q.completed.DriveFileID == "" || q.completed.DriveLink == "" {
		t.Fatalf("retry did not complete the published parent: %+v", q.completed)
	}
	if len(rec.got) != 1 {
		t.Fatalf("assembler re-ran on the publication retry (calls=%d)", len(rec.got))
	}
}

// panicPublisher proves a path never reaches Drive.
type panicPublisher struct{}

func (panicPublisher) Publish(context.Context, drive.PublishRequest) (drive.Result, error) {
	panic("publisher must not be called for an already-published artifact")
}

// TestParentFinalizerSkipsUploadForAnAlreadyPublishedArtifact pins the other
// half of idempotency: if the upload succeeded but the completion report was
// lost, the durable artifact already carries its Drive identity and the retry
// must re-report completion without uploading a second copy.
func TestParentFinalizerSkipsUploadForAnAlreadyPublishedArtifact(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	published := queue.Artifact{
		Kind: "parent", StorageKey: strings.Repeat("a", 64), ArtifactHash: strings.Repeat("a", 64),
		ContentType: "video/mp4", SizeBytes: 2, FrameCount: 20, DurationUS: 666_667,
		DriveFileID: "already-published", DriveLink: "https://drive.example.com/file/d/already-published",
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{
		ID: "parent", Lease: time.Hour, PublicationPolicy: string(PublicationObjectStoreAndDrive), Artifact: &published,
	}}
	rec := &recordingAssembler{}
	f := NewParentFinalizer(q, store, rec, panicPublisher{}, "worker", t.TempDir())

	finalized, artifact, err := f.Finalize(ctx, "parent", 0, 20)
	if err != nil || !finalized {
		t.Fatalf("finalized=%t err=%v", finalized, err)
	}
	if artifact.DriveFileID != published.DriveFileID || q.completed == nil || q.completed.DriveFileID != published.DriveFileID {
		t.Fatalf("published identity was not reused: artifact=%+v completed=%+v", artifact, q.completed)
	}
	if len(rec.got) != 0 {
		t.Fatalf("assembler ran for an already-published artifact (calls=%d)", len(rec.got))
	}
}

// TestFinalizeFromChildrenDerivesRangeAndReadsOnceBeforeTheClaim pins the
// completion-path contract the worker relies on. The worker used to read the
// child family itself just to learn first/last frame, then hand the finalizer
// bounds it immediately re-read — one duplicate Children() round-trip per
// completed chunk. FinalizeFromChildren derives the range from the same read it
// validates, so the protocol is exactly children → claim → children.
//
// A third read means the duplicate round-trip is back; a derived range that
// disagrees with the family's own span would assemble the wrong window.
// TestParentFinalizerPublishesThroughTheStagedLane covers the single-pass
// parent publication: when the backend exposes staging, the finished parent is
// uploaded and hashed in one read instead of artifactFromFile + PutFile.
func TestParentFinalizerPublishesThroughTheStagedLane(t *testing.T) {
	ctx := context.Background()
	backend := newStagingMem()
	store := storage.New(backend, storage.Options{L2Dir: t.TempDir()})
	if err := store.Put(ctx, "chunk-a", []byte("A")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "chunk-b", []byte("B")); err != nil {
		t.Fatal(err)
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children}
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	stubParentProbe(f)

	finalized, artifact, err := f.Finalize(ctx, "parent-staged", 0, 20)
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if !finalized || q.completed == nil || artifact.SizeBytes != 2 || artifact.StorageKey == "" {
		t.Fatalf("finalized=%t completed=%+v artifact=%+v", finalized, q.completed, artifact)
	}
	backend.mu.Lock()
	uploads := backend.uploads
	finalizedSessions := len(backend.finalized)
	backend.mu.Unlock()
	if uploads != 1 || finalizedSessions != 1 {
		t.Fatalf("staged parent uploads=%d finalized=%d, want 1 and 1", uploads, finalizedSessions)
	}
}

func TestFinalizeFromChildrenDerivesRangeAndReadsOnceBeforeTheClaim(t *testing.T) {
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	if err := store.Put(ctx, "chunk-a", []byte("A")); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "chunk-b", []byte("B")); err != nil {
		t.Fatal(err)
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children}
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	stubParentProbe(f)

	finalized, _, err := f.FinalizeFromChildren(ctx, "parent")
	if err != nil {
		t.Fatalf("finalize from children: %v", err)
	}
	if !finalized || q.completed == nil {
		t.Fatalf("finalized=%t completed=%+v", finalized, q.completed)
	}
	want := []string{"children", "claim", "children"}
	if strings.Join(q.events, ",") != strings.Join(want, ",") {
		t.Fatalf("protocol = %v, want %v (a third read is the duplicate round-trip this entry point exists to remove)", q.events, want)
	}
	// The derived range must be the family's span: assembling [0,20) is only
	// correct if start/end came from children[0].Start and children[last].End.
	if q.completed.SizeBytes != 2 {
		t.Fatalf("assembled artifact = %+v, want both chunks concatenated", q.completed)
	}
}

// TestFinalizeFromChildrenRejectsAFamilyWithPartialRanges pins fail-closed
// behavior: a partially ranged child family is not a normal run-correlation
// family and must not be assembled or claimed.
func TestFinalizeFromChildrenRejectsAFamilyWithPartialRanges(t *testing.T) {
	cases := map[string][]*queue.Job{
		"mixed ranged and unranged children": {
			{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
			{ID: "c1", ChunkIndex: 1, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
		},
	}
	for name, children := range cases {
		t.Run(name, func(t *testing.T) {
			q := &finalizerQueue{children: children}
			f := NewParentFinalizer(q, nil, finalizerAssembler{}, nil, "worker", t.TempDir())
			finalized, _, err := f.FinalizeFromChildren(context.Background(), "parent")
			if err == nil || finalized {
				t.Fatalf("finalized=%t err=%v, want a refusal", finalized, err)
			}
			for _, event := range q.events {
				if event == "claim" {
					t.Fatalf("the parent must not be claimed for a family that cannot be assembled: %v", q.events)
				}
			}
		})
	}
}

func TestFinalizeFromChildrenIgnoresUnrangedCorrelationChildren(t *testing.T) {
	q := &finalizerQueue{children: []*queue.Job{
		{ID: "ordinary-render-child", ChunkIndex: 0, State: queue.StateCompleted, Artifact: &queue.Artifact{StorageKey: "artifact"}},
	}}
	f := NewParentFinalizer(q, nil, nil, nil, "worker", t.TempDir())
	finalized, _, err := f.FinalizeFromChildren(context.Background(), "pipeline-run-parent")
	if err != nil || finalized {
		t.Fatalf("unranged run-correlation family: finalized=%t err=%v, want not-applicable without error", finalized, err)
	}
	if q.claimed {
		t.Fatal("ordinary correlated render jobs must not claim the parent finalization lease")
	}
}

// recordingAssembler captures the assembly request while still materialising
// the output file the artifact probe reads afterwards.
type recordingAssembler struct {
	finalizerAssembler
	got []chronon.AssembleRequest
}

func (r *recordingAssembler) Assemble(ctx context.Context, req chronon.AssembleRequest) error {
	r.got = append(r.got, req)
	return r.finalizerAssembler.Assemble(ctx, req)
}

// anchorPlanJSON builds the anchor's semantic plan document — the FULL
// mapping (audio block + source asset), which is what the chunk producer
// submits for the anchor while children carry the video-only mapping.
func anchorPlanJSON(sourceHash string, withAudio bool) json.RawMessage {
	audio := ""
	if withAudio {
		audio = `,"audio":{"mode":"copy_if_compatible","codec":"aac","sample_rate":48000,"channels":2}`
	}
	return json.RawMessage(fmt.Sprintf(
		`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chunk-parent","video_id":"source-asset-001","width":1920,"height":1080,"fps_num":24,"fps_den":1,"output_profile_id":"VELOX_ASSEMBLY_READY_V1","duration_ms":2000,"source":{"asset_id":"source-asset-001","path":"assets/semantic/source-asset-001/source.mp4","sha256":%q},"items":[]%s}`,
		sourceHash, audio))
}

func audioAwareFamily(t *testing.T, withAudio bool) (*finalizerQueue, *storage.Client, []byte, string) {
	t.Helper()
	ctx := context.Background()
	store := storage.New(storage.NewMemory(), storage.Options{L2Dir: t.TempDir()})
	sourceBytes := []byte("source-media-with-audio-stream")
	sourceHash := fmt.Sprintf("%x", sha256.Sum256(sourceBytes))
	if err := store.Put(ctx, sourceHash, sourceBytes); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"chunk-a", "chunk-b"} {
		if err := store.Put(ctx, key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	children := []*queue.Job{
		{ID: "c0", ChunkIndex: 0, FrameRange: &queue.FrameRange{Start: 0, End: 10}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-a")},
		{ID: "c1", ChunkIndex: 1, FrameRange: &queue.FrameRange{Start: 10, End: 20}, State: queue.StateCompleted, Artifact: copySafeChunkArtifact("chunk-b")},
	}
	q := &finalizerQueue{children: children, claimResult: &queue.Job{
		ID: "parent", Lease: time.Hour, RenderPlan: anchorPlanJSON(sourceHash, withAudio),
	}}
	return q, store, sourceBytes, sourceHash
}

// TestParentFinalizerMuxesSourceAudioOnce pins the audio-aware assembly
// contract: the family anchor is the SINGLE audio owner. Children are
// video-only (silent segments), the anchor's plan document carries the audio
// block + source asset, so the finalizer resolves the source through the
// store and hands the assembler exactly ONE audio mux request over the
// concatenated video. The parent keeps the classic MP4 because it carries
// audio.
func TestParentFinalizerMuxesSourceAudioOnce(t *testing.T) {
	q, store, sourceBytes, _ := audioAwareFamily(t, true)
	rec := &recordingAssembler{}
	f := NewParentFinalizer(q, store, rec, nil, "worker", t.TempDir())
	stubParentProbe(f)
	finalized, _, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !finalized {
		t.Fatal("family must finalize")
	}
	if len(rec.got) != 1 {
		t.Fatalf("assembler calls = %d, want 1 (the source stream is muxed exactly once)", len(rec.got))
	}
	req := rec.got[0]
	if req.AudioSourcePath == "" {
		t.Fatal("anchor must mux the source audio over the assembled video")
	}
	if req.AudioTargetSampleRate != 48000 {
		t.Fatalf("audio target sample rate = %d, want 48000 (the plan's declared rate)", req.AudioTargetSampleRate)
	}
	if req.FragmentedMP4 {
		t.Fatal("an audio-bearing parent keeps the classic MP4")
	}
	if data, err := os.ReadFile(req.AudioSourcePath); err != nil || !bytes.Equal(data, sourceBytes) {
		t.Fatalf("audio source must be the hash-verified store materialisation: %v", err)
	}
}

// TestParentFinalizerSilentAnchorStaysFragmented pins the no-audio lane: a
// plan document with no audio block leaves the family silent and fragmented
// (bytes final when appended), with no audio mux request at all.
func TestParentFinalizerSilentAnchorStaysFragmented(t *testing.T) {
	q, store, _, _ := audioAwareFamily(t, false)
	rec := &recordingAssembler{}
	f := NewParentFinalizer(q, store, rec, nil, "worker", t.TempDir())
	stubParentProbe(f)
	finalized, _, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !finalized {
		t.Fatal("family must finalize")
	}
	if len(rec.got) != 1 {
		t.Fatalf("assembler calls = %d, want 1", len(rec.got))
	}
	req := rec.got[0]
	if req.AudioSourcePath != "" || req.AudioTargetSampleRate != 0 {
		t.Fatalf("silent family must carry no audio mux request: %+v", req)
	}
	if !req.FragmentedMP4 {
		t.Fatal("a silent parent is assembled as a fragmented MP4")
	}
}

// TestParentFinalizerProbeUsesPlanFrameCount pins the probe input that removes
// the full -count_frames decode from the parent path: the anchor plan already
// certifies the canvas duration, so the probe must receive it instead of
// re-deriving it from a 30-minute artifact.
func TestParentFinalizerProbeUsesPlanFrameCount(t *testing.T) {
	q, store, _, _ := audioAwareFamily(t, true)
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	got := -1
	f.probeFile = func(_ context.Context, _ string, known int) (media.ProbeResult, error) {
		got = known
		return media.ProbeResult{
			Container: "mp4", DurationUS: 2_000_000, FrameCount: known,
			HasVideo: true, VideoStreams: 1, VideoCodec: "h264",
		}, nil
	}
	if _, _, err := f.Finalize(context.Background(), "parent", 0, 20); err != nil {
		t.Fatal(err)
	}
	if got != 48 {
		t.Fatalf("probe known frame count = %d, want the plan's 48 (2000ms @ 24fps)", got)
	}
}

// TestParentFinalizerKeepsDurableArtifactWhenProbeFails pins the artifact-first
// rule on the worker: the assembled parent is already stored when the probe
// runs, so a probe failure must leave the bytes recorded for a publication-only
// retry instead of letting the lease expire and re-assembling the family.
func TestParentFinalizerKeepsDurableArtifactWhenProbeFails(t *testing.T) {
	q, store, _, _ := audioAwareFamily(t, true)
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	f.probeFile = func(context.Context, string, int) (media.ProbeResult, error) {
		return media.ProbeResult{}, &media.ProbeError{Kind: media.ProbeFailureTimeout, Err: context.DeadlineExceeded}
	}
	finalized, artifact, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err == nil || finalized {
		t.Fatalf("finalized=%t err=%v, want a classified probe failure", finalized, err)
	}
	if artifact.StorageKey == "" {
		t.Fatal("the failed probe must return the persisted artifact identity")
	}
	if q.rendered == nil || q.rendered.StorageKey == "" {
		t.Fatalf("a durable parent must be recorded for a publication-only retry, got %+v", q.rendered)
	}
	if q.completed != nil {
		t.Fatal("an uncertified parent must not complete")
	}
}

// TestParentFinalizerResumesDurableArtifactWithoutFacts pins the resume half:
// the second claim finds the stored bytes with no structural facts, certifies
// them from the store, and completes without assembling again.
func TestParentFinalizerResumesDurableArtifactWithoutFacts(t *testing.T) {
	q, store, _, _ := audioAwareFamily(t, true)
	f := NewParentFinalizer(q, store, finalizerAssembler{}, nil, "worker", t.TempDir())
	calls := 0
	f.probeFile = func(_ context.Context, _ string, known int) (media.ProbeResult, error) {
		calls++
		if calls == 1 {
			return media.ProbeResult{}, &media.ProbeError{Kind: media.ProbeFailureTimeout, Err: context.DeadlineExceeded}
		}
		return media.ProbeResult{
			Container: "mp4", DurationUS: 2_000_000, FrameCount: known,
			HasVideo: true, VideoStreams: 1, VideoCodec: "h264",
		}, nil
	}
	if finalized, _, err := f.Finalize(context.Background(), "parent", 0, 20); err == nil || finalized {
		t.Fatalf("first attempt must fail the probe: finalized=%t err=%v", finalized, err)
	}
	finalized, artifact, err := f.Finalize(context.Background(), "parent", 0, 20)
	if err != nil || !finalized {
		t.Fatalf("resume: finalized=%t err=%v", finalized, err)
	}
	if artifact.FrameCount != 48 || artifact.DurationUS != 2_000_000 {
		t.Fatalf("resumed artifact facts = frames %d duration %d, want 48/2000000", artifact.FrameCount, artifact.DurationUS)
	}
	if q.completed == nil {
		t.Fatal("the resumed parent must complete")
	}
}
