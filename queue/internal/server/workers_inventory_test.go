package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Marcuss-ops/RenderingGen/queue/client"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/model"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/repository/memory"
	"github.com/Marcuss-ops/RenderingGen/queue/internal/service"
)

func newMemoryRepo(t *testing.T) *memory.Repository {
	t.Helper()
	return memory.New(30*time.Second, 3)
}

func mustJSON(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(raw)
}

// TestCapabilitiesServesTheVersionedContract pins the VeloxEditiingg #47
// step-2 wire: GET /capabilities answers with the versioned
// model.InventoryDocument whose JSON keys are the shared contract fixture
// (testdata/inventory_contract_v1.json) the producer parser in PipelineGen
// tests against. The document extends, never replaces, the legacy capability
// union.
func TestCapabilitiesServesTheVersionedContract(t *testing.T) {
	repo := newMemoryRepo(t)
	svc := service.New(repo)
	svc.SetWorkerRepository(repo, 90*time.Second)
	srv := New(svc)
	srv.SetRevision("queue-sha-test")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// One live worker proving the full vocabulary the fixture pins.
	w := model.Worker{
		ID:                  "w-contract",
		Status:              model.WorkerStatusReady,
		RenderingGenVersion: "0.1.2",
		Capabilities: []string{
			"overlay.effect.vignette", "codec.h264_nvenc",
			"codec.libx264", model.CopyOnlyCapability,
		},
	}
	reg, err := http.Post(ts.URL+"/workers/register", "application/json", mustJSON(t, w))
	if err != nil {
		t.Fatalf("register worker: %v", err)
	}
	reg.Body.Close()
	if reg.StatusCode != http.StatusOK && reg.StatusCode != http.StatusNoContent {
		t.Fatalf("register worker: HTTP %d", reg.StatusCode)
	}

	resp, err := http.Get(ts.URL + "/capabilities")
	if err != nil {
		t.Fatalf("get capabilities: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capabilities: HTTP %d", resp.StatusCode)
	}
	var doc model.InventoryDocument
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("decode inventory document: %v", err)
	}

	// The fixture is the shared contract: the emitted document must carry the
	// same shape (every key the producer parses), with issued_at the only
	// field that legitimately differs between runs.
	fixtureRaw, err := os.ReadFile("testdata/inventory_contract_v1.json")
	if err != nil {
		t.Fatalf("read contract fixture: %v", err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(fixtureRaw, &fixture); err != nil {
		t.Fatalf("decode contract fixture: %v", err)
	}
	emitted, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var emittedKeys map[string]any
	if err := json.Unmarshal(emitted, &emittedKeys); err != nil {
		t.Fatal(err)
	}
	for key := range fixture {
		if _, ok := emittedKeys[key]; !ok {
			t.Fatalf("emitted document is missing contract key %q (fixture %s)", key, fixtureRaw)
		}
	}
	if doc.ContractVersion != model.InventoryContractVersion {
		t.Fatalf("contract_version = %d, want %d", doc.ContractVersion, model.InventoryContractVersion)
	}
	if doc.MasterRevision != "queue-sha-test" {
		t.Fatalf("master_revision = %q, want the configured queue revision", doc.MasterRevision)
	}
	if got, want := doc.WorkerRevision, "0.1.2"; got != want {
		t.Fatalf("worker_revision = %q, want %q", got, want)
	}
	if doc.TTLSeconds != 90 || !doc.CopyOnly || len(doc.Codecs) != 2 {
		t.Fatalf("document %+v does not match the pinned contract values", doc)
	}
	if len(doc.Capabilities) != 4 {
		t.Fatalf("capabilities = %v, want the four-proved union", doc.Capabilities)
	}
}

// TestCapabilitiesDocumentIsToleratedByLegacyProducerClient drives the queue
// Go client against the versioned endpoint: the legacy Capabilities() reader
// must keep answering with the union (the document extends the legacy shape).
func TestCapabilitiesDocumentIsToleratedByLegacyProducerClient(t *testing.T) {
	repo := newMemoryRepo(t)
	svc := service.New(repo)
	svc.SetWorkerRepository(repo, 90*time.Second)
	srv := New(svc)
	srv.SetRevision("queue-sha-test")
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	w := model.Worker{ID: "w-doc", Status: model.WorkerStatusReady, Capabilities: []string{"overlay.effect.vignette"}}
	reg, err := http.Post(ts.URL+"/workers/register", "application/json", mustJSON(t, w))
	if err != nil {
		t.Fatal(err)
	}
	reg.Body.Close()

	client := client.New(ts.URL)
	capabilities, err := client.Capabilities(t.Context())
	if err != nil {
		t.Fatalf("legacy capabilities over the versioned endpoint: %v", err)
	}
	if len(capabilities) != 1 || capabilities[0] != "overlay.effect.vignette" {
		t.Fatalf("capabilities = %v, want the advertised union", capabilities)
	}
	doc, err := client.Inventory(t.Context())
	if err != nil {
		t.Fatalf("inventory document: %v", err)
	}
	if doc.MasterRevision != "queue-sha-test" || doc.ContractVersion != model.InventoryContractVersion {
		t.Fatalf("inventory document %+v lost the issuing revision", doc)
	}
}
