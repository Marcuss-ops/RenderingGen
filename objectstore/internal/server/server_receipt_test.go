package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestPutReturnsAuthoritativeReceipt pins the write acknowledgement that lets
// a producer skip its post-PUT HEAD: the body describes the bytes the verifying
// store just installed, not the request that offered them.
func TestPutReturnsAuthoritativeReceipt(t *testing.T) {
	ts := newServer(t)
	body := "receipt-verified payload"
	key := digestOf(body)

	req, err := http.NewRequest(http.MethodPut, ts.URL+"/objects/"+key, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("put: want 201, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("receipt content type = %q, want application/json", ct)
	}
	var receipt struct {
		Version        string `json:"version"`
		SHA256         string `json:"sha256"`
		SizeBytes      int64  `json:"size_bytes"`
		CommittedAt    string `json:"committed_at"`
		StoreID        string `json:"store_id"`
		RetentionUntil string `json:"retention_until"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&receipt); err != nil {
		t.Fatalf("decode receipt: %v", err)
	}
	if receipt.Version != "objectstore.receipt.v1" {
		t.Fatalf("receipt version = %q", receipt.Version)
	}
	if receipt.SHA256 != key {
		t.Fatalf("receipt sha = %q, want %q", receipt.SHA256, key)
	}
	if receipt.SizeBytes != int64(len(body)) {
		t.Fatalf("receipt size = %d, want %d", receipt.SizeBytes, len(body))
	}
	if receipt.CommittedAt == "" || receipt.StoreID == "" {
		t.Fatalf("receipt is missing commit facts: %+v", receipt)
	}
}

// TestPutRejectionCarriesNoReceipt keeps the failure side fail-closed: a 422
// body is the store's error text, never a receipt a client could mistake for a
// successful acknowledgement.
func TestPutRejectionCarriesNoReceipt(t *testing.T) {
	ts := newServer(t)
	key := digestOf("the expected bytes")
	req, err := http.NewRequest(http.MethodPut, ts.URL+"/objects/"+key, strings.NewReader("different bytes"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("put mismatch: want 422, got %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if strings.Contains(string(body), "objectstore.receipt.v1") {
		t.Fatalf("rejected PUT returned a receipt: %s", body)
	}
}
