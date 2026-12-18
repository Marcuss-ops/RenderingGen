package service

import (
	"context"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
)

// TestWorkerInventoryCarriesTheVersionedContract pins the VeloxEditiingg #47
// step-2 document the service assembles: the capability union of the LIVE
// workers, the conservative worker revision, the staleness window as the
// freshness bound, and the copy-only lane only when a live worker proves it.
func TestWorkerInventoryCarriesTheVersionedContract(t *testing.T) {
	svc, _, _, resync := newWorkerService(t)

	// Two live workers advertising overlapping capabilities. The disagreeing
	// RenderingGenVersion must resolve to the OLDEST one: the inventory
	// vouches for the least capable build in the fleet.
	if err := svc.RegisterWorker(context.Background(), model.Worker{
		ID: "w-cap", Status: model.WorkerStatusReady, RenderingGenVersion: "0.1.2",
		Capabilities: []string{"overlay.effect.vignette", "codec.h264_nvenc", model.CopyOnlyCapability},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(context.Background(), model.Worker{
		ID: "w-cap2", Status: model.WorkerStatusReady, RenderingGenVersion: "0.2.0",
		Capabilities: []string{"overlay.effect.vignette", "codec.libx264"},
	}); err != nil {
		t.Fatal(err)
	}
	resync() // heartbeats are stamped with the wall clock

	doc, err := svc.WorkerInventory(context.Background())
	if err != nil {
		t.Fatalf("worker inventory: %v", err)
	}
	if doc.ContractVersion != model.InventoryContractVersion {
		t.Fatalf("contract_version = %d, want %d", doc.ContractVersion, model.InventoryContractVersion)
	}
	if got, want := doc.WorkerRevision, "0.1.2"; got != want {
		t.Fatalf("worker_revision = %q, want the oldest live build %q", got, want)
	}
	if doc.TTLSeconds != 90 {
		t.Fatalf("ttl_seconds = %d, want the 90s staleness window", doc.TTLSeconds)
	}
	if !doc.CopyOnly {
		t.Fatalf("copy_only = false, want true: a live worker advertises %s", model.CopyOnlyCapability)
	}
	if len(doc.Codecs) != 2 {
		t.Fatalf("codecs = %v, want the two codec-prefixed capabilities", doc.Codecs)
	}
	if doc.IssuedAt == "" {
		t.Fatalf("issued_at must be stamped")
	}
	if _, err := time.Parse(time.RFC3339, doc.IssuedAt); err != nil {
		t.Fatalf("issued_at %q is not RFC3339: %v", doc.IssuedAt, err)
	}

	// The union is exactly the same answer WorkerCapabilities gives: the
	// document extends the legacy shape, it does not replace it.
	union, err := svc.WorkerCapabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(union) != len(doc.Capabilities) {
		t.Fatalf("document capabilities %v diverge from the legacy union %v", doc.Capabilities, union)
	}
	for i := range union {
		if union[i] != doc.Capabilities[i] {
			t.Fatalf("capabilities[%d] = %q, want %q", i, doc.Capabilities[i], union[i])
		}
	}
}

// TestWorkerInventoryExcludesFrozenWorkers pins the liveness gate: a worker
// outside its staleness window contributes no capability, no revision and no
// copy-only claim — the inventory is what the running fleet proves, not what
// rows remember.
func TestWorkerInventoryExcludesFrozenWorkers(t *testing.T) {
	svc, _, advance, resync := newWorkerService(t)
	if err := svc.RegisterWorker(context.Background(), model.Worker{
		ID: "w-cold", Status: model.WorkerStatusReady, RenderingGenVersion: "0.1.2",
		Capabilities: []string{model.CopyOnlyCapability},
	}); err != nil {
		t.Fatal(err)
	}
	resync()

	advance(2 * time.Hour) // past the 90s window: frozen
	doc, err := svc.WorkerInventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Capabilities) != 0 {
		t.Fatalf("frozen fleet must advertise nothing, got %v", doc.Capabilities)
	}
	if doc.WorkerRevision != "" {
		t.Fatalf("frozen fleet must claim no revision, got %q", doc.WorkerRevision)
	}
	if doc.CopyOnly {
		t.Fatalf("frozen fleet must not claim the copy-only lane")
	}
}
