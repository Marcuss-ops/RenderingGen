package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJobEnvelopeContractFile pins the checked-in envelope contract
// (contracts/renderinggen.job.v1.schema.json) to the wire constants this
// package owns and to the single accepted render_plan boundary.
//
// The contract used to accept BOTH the semantic overlay-plan.v1 and a concrete
// chronon.render-plan.v2 through an anyOf branch, while the runtime accepts
// only the semantic document. A producer following the schema (or the queue
// README that quoted it) was therefore rejected at claim time. This test makes
// the schema a checked projection of the boundary: the concrete branch may not
// come back, and the document identity must match JobSchemaV1/JobSchemaVersionV1.
func TestJobEnvelopeContractFile(t *testing.T) {
	// `go test` runs with the package directory as CWD: queue/client -> repo root.
	path := filepath.Join("..", "..", "contracts", "renderinggen.job.v1.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read job envelope contract: %v", err)
	}

	var doc struct {
		Required   []string `json:"required"`
		Properties struct {
			Schema struct {
				Const string `json:"const"`
			} `json:"schema"`
			Version struct {
				Const int `json:"const"`
			} `json:"version"`
			RenderPlan struct {
				Ref   string            `json:"$ref"`
				AnyOf []json.RawMessage `json:"anyOf"`
			} `json:"render_plan"`
			PublicationPolicy struct {
				Enum []string `json:"enum"`
			} `json:"publication_policy"`
			DaemonAdmissionWaitMS struct {
				Minimum float64 `json:"minimum"`
				Maximum float64 `json:"maximum"`
			} `json:"daemon_admission_wait_ms"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode job envelope contract: %v", err)
	}

	if got := doc.Properties.Schema.Const; got != JobSchemaV1 {
		t.Errorf("contract schema.const = %q, want %q (queue/client owns the value)", got, JobSchemaV1)
	}
	if got := doc.Properties.Version.Const; got != JobSchemaVersionV1 {
		t.Errorf("contract version.const = %d, want %d (queue/client owns the value)", got, JobSchemaVersionV1)
	}
	if !containsString(doc.Properties.PublicationPolicy.Enum, PublicationObjectStoreOnly) || !containsString(doc.Properties.PublicationPolicy.Enum, PublicationObjectStoreAndDrive) {
		t.Errorf("publication_policy enum = %v, want both supported policy constants", doc.Properties.PublicationPolicy.Enum)
	}
	if doc.Properties.DaemonAdmissionWaitMS.Minimum != 0 || doc.Properties.DaemonAdmissionWaitMS.Maximum <= 0 {
		t.Errorf("daemon_admission_wait_ms bounds = [%v,%v], want finite non-negative range", doc.Properties.DaemonAdmissionWaitMS.Minimum, doc.Properties.DaemonAdmissionWaitMS.Maximum)
	}
	for _, field := range []string{"id", "schema", "version", "render_plan", "assets"} {
		if !containsString(doc.Required, field) {
			t.Errorf("contract must require %q", field)
		}
	}

	// The render_plan boundary is semantic-only: exactly one $ref, to
	// overlay-plan.v1. No anyOf, and no concrete Chronon plan anywhere.
	if len(doc.Properties.RenderPlan.AnyOf) != 0 {
		t.Errorf("render_plan must not accept multiple contracts (anyOf has %d branches)", len(doc.Properties.RenderPlan.AnyOf))
	}
	if !strings.HasSuffix(doc.Properties.RenderPlan.Ref, "/overlay-plan.v1.schema.json") {
		t.Errorf("render_plan $ref = %q, want it to end in /overlay-plan.v1.schema.json", doc.Properties.RenderPlan.Ref)
	}
	// No $ref anywhere in the document may point at a concrete Chronon plan;
	// prose may name it, a contract reference may not.
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("decode job envelope contract (generic): %v", err)
	}
	for _, ref := range collectRefs(generic) {
		if strings.Contains(ref, "chronon") {
			t.Errorf("job envelope contract must not $ref a concrete Chronon contract: %q", ref)
		}
	}
}

// The renderer produces artifacts, not publications. Social delivery lives in
// the Master, which resolves destinations, holds provider credentials and knows
// which channel a video goes to. If any of that vocabulary appeared in this
// contract the renderer would have to learn about OAuth, per-platform formats
// and channel identity — the coupling the queue boundary exists to prevent.
//
// publication_policy is deliberately NOT social vocabulary: it only decides
// whether the artifact is also written to the worker's own Drive destination.
func TestJobEnvelopeCarriesNoSocialDeliveryVocabulary(t *testing.T) {
	path := filepath.Join("..", "..", "contracts", "renderinggen.job.v1.schema.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read job envelope contract: %v", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("decode job envelope contract: %v", err)
	}
	if closed, ok := schema["additionalProperties"].(bool); !ok || closed {
		t.Fatalf("job envelope must stay closed (additionalProperties: false), got %v", schema["additionalProperties"])
	}

	forbidden := []string{"destination", "channel", "platform", "privacy", "oauth", "credential", "social", "publishing", "post_target"}
	for _, name := range collectPropertyNames(schema) {
		lower := strings.ToLower(name)
		if lower == "publication_policy" {
			continue
		}
		for _, word := range forbidden {
			if strings.Contains(lower, word) {
				t.Errorf("renderer job contract carries social field %q (matched %q); social delivery belongs to the Master", name, word)
			}
		}
	}
}

// collectPropertyNames walks a decoded JSON schema and returns every property
// name it declares, at any depth.
func collectPropertyNames(node any) []string {
	var names []string
	switch typed := node.(type) {
	case map[string]any:
		if properties, ok := typed["properties"].(map[string]any); ok {
			for name, child := range properties {
				names = append(names, name)
				names = append(names, collectPropertyNames(child)...)
			}
		}
		for key, child := range typed {
			if key == "properties" {
				continue
			}
			if key == "$defs" || key == "definitions" {
				if definitions, ok := child.(map[string]any); ok {
					for _, definition := range definitions {
						names = append(names, collectPropertyNames(definition)...)
					}
				}
				continue
			}
			names = append(names, collectPropertyNames(child)...)
		}
	case []any:
		for _, item := range typed {
			names = append(names, collectPropertyNames(item)...)
		}
	}
	return names
}

// collectRefs walks a decoded JSON document and returns every "$ref" value.
func collectRefs(v any) []string {
	var refs []string
	switch node := v.(type) {
	case map[string]any:
		for key, val := range node {
			if key == "$ref" {
				if s, ok := val.(string); ok {
					refs = append(refs, s)
				}
				continue
			}
			refs = append(refs, collectRefs(val)...)
		}
	case []any:
		for _, item := range node {
			refs = append(refs, collectRefs(item)...)
		}
	}
	return refs
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
