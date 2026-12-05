package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDecodeRequestBodyRejectsUnknownField pins the strict boundary: a typo in
// a transition body must be a 400 naming the field, never a silently ignored
// value that falls back to a default.
func TestDecodeRequestBodyRejectsUnknownField(t *testing.T) {
	body := `{"worker":"w1","lease_generation":1,"execution_polcy":"cpu_only"}`
	req := httptest.NewRequest(http.MethodPost, "/jobs/j1/complete", strings.NewReader(body))
	rec := httptest.NewRecorder()
	var dst struct {
		Worker          string `json:"worker"`
		LeaseGeneration int64  `json:"lease_generation"`
	}
	if decodeRequestBody(rec, req, &dst) {
		t.Fatal("decodeRequestBody accepted a body with an unknown field")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "execution_polcy") {
		t.Fatalf("error body %q does not name the unknown field", rec.Body.String())
	}
}

// TestDecodeRequestBodyAcceptsKnownFields keeps the strictness from turning
// into a blanket rejection of valid transition bodies.
func TestDecodeRequestBodyAcceptsKnownFields(t *testing.T) {
	body := `{"worker":"w1","lease_generation":7}`
	req := httptest.NewRequest(http.MethodPost, "/jobs/j1/renew", strings.NewReader(body))
	rec := httptest.NewRecorder()
	var dst struct {
		Worker          string `json:"worker"`
		LeaseGeneration int64  `json:"lease_generation"`
	}
	if !decodeRequestBody(rec, req, &dst) {
		t.Fatalf("decodeRequestBody rejected a valid body: %s", rec.Body.String())
	}
	if dst.Worker != "w1" || dst.LeaseGeneration != 7 {
		t.Fatalf("decoded = %+v, want worker w1 generation 7", dst)
	}
}
