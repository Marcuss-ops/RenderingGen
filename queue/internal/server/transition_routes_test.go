package server

import (
	"net/http"
	"testing"
)

func TestTransitionHandlersRejectMalformedWorkerLease(t *testing.T) {
	ts := newServer(t)
	bodies := []string{`{}`, `{"worker":"w"}`, `{"lease_generation":1}`}
	paths := []string{
		"/jobs/x/complete", "/jobs/x/rendered", "/jobs/x/fail",
		"/jobs/x/fail-permanent", "/jobs/x/renew", "/jobs/x/progress",
	}
	for _, p := range paths {
		for _, body := range bodies {
			resp := post(t, ts.URL+p, body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("%s %s: status=%d, want 400", p, body, resp.StatusCode)
			}
			resp.Body.Close()
		}
	}
}
