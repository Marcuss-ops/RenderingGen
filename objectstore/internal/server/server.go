// Package server exposes the object store over HTTP.
//
// Contract (matches the RenderingGen worker's HTTP L3 backend):
//
//	PUT  /objects/{key}        -> 201 | 400 malformed content address | 413 too large | 422 bytes do not hash to key
//	GET  /objects/{key}        -> 200 body | 400 malformed content address | 404
//	HEAD /objects/{key}        -> 200 | 400 malformed content address | 404
//	GET  /objects/{key}/verify -> 200 (verified) | 400 | 404 | 409 (stored bytes contradict the address)
//	DELETE /objects/{key}      -> 204 (idempotent) | 400 malformed address; PRIVATE bearer token only
//	PUT    /objects/staging/{session}          -> 201 {session, sha256, size_bytes} (streaming pending write)
//	POST   /objects/staging/{session}/finalize -> 201 {ok, key} | 400 | 404 | 422
//	DELETE /objects/staging/{session}          -> 204 (idempotent abort)
//	GET  /health               -> 200 {"status", "store", "build"}
//
// {key} is a content address, not a name: it must be the lowercase SHA-256 hex
// digest of the body. The store (internal/store) recomputes the digest while
// streaming the upload and refuses to install anything that disagrees, so 201
// is a statement about the BYTES and never about the key. A caller that
// publishes the wrong bytes under a valid address gets 422 and leaves no
// object behind, instead of poisoning the address for every later reader.
//
// GET/HEAD stay cheap existence probes (they never re-read the bytes), so
// /verify is the explicit way to ask the stronger question — "are the bytes
// stored here actually the ones this address names?" — which is what an
// operator needs after a volume restore or a disk migration.
//
// The handlers are written against store.Backend, not against the disk
// adapter: this deployment ships the single-node filesystem backend, and a
// deployment that needs several replicas behind a load balancer supplies a
// backend over a shared content-addressed store instead. None of the statuses
// above depend on where the bytes live, so the HTTP contract above is the same
// for every backend.
package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Marcuss-ops/RenderingGen/objectstore/internal/buildinfo"
	"github.com/Marcuss-ops/RenderingGen/objectstore/internal/store"
)

// Server wraps the store with HTTP handlers.
type Server struct {
	store store.Backend
	// build, when set, supplies the runtime build identity published as the
	// "build" object on /health. A function rather than a value: the executable
	// digest is computed once and memoized, and a live accessor keeps the
	// handler free of construction-order coupling with the composition root.
	build func() buildinfo.Identity
}

// New creates a server backed by the given storage backend. The filesystem
// adapter (store.New) and the in-process adapter (store.NewMemory) are both
// accepted; so is any implementation of store.Backend over a shared store.
func New(b store.Backend) *Server {
	return &Server{store: b}
}

// SetBuildInfo installs the runtime build-identity accessor. The composition
// root wires buildinfo.Current; tests may pass a fixed tuple. Until it is
// wired, /health omits the field rather than publishing an empty document.
func (s *Server) SetBuildInfo(fn func() buildinfo.Identity) {
	s.build = fn
}

// Handler returns the HTTP handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /objects/{key}", s.put)
	mux.HandleFunc("GET /objects/{key}", s.get)
	// HEAD is the cheap existence probe used by uploaders (PipelineGen's
	// clip-executor prefetch) to skip re-uploading an object that is already
	// staged under its content address. 200 is trustworthy precisely because
	// PUT verifies the digest before installing: an object reachable under a
	// key was proven to hash to that key, so the probe does not have to re-read
	// the (possibly multi-GB) bytes to answer.
	mux.HandleFunc("HEAD /objects/{key}", s.head)
	// /verify re-hashes the stored object. It is a separate route (GET/HEAD
	// answer from the directory entry alone) so the expensive check is always
	// an explicit request, never a surprise on the hot read path.
	mux.HandleFunc("GET /objects/{key}/verify", s.verify)
	// DELETE is the post-job release for one-shot artifacts (the final audio
	// master). It is deliberately NOT reachable through a signed public URL:
	// publicReadMiddleware only accepts a signature for GET, so only a caller
	// holding OBJECTSTORE_TOKEN can remove an object.
	mux.HandleFunc("DELETE /objects/{key}", s.deleteObject)
	// Staging: the streaming pending-write flow for producers whose bytes are
	// final while they are appended (fragmented MP4 overlay artifacts). The
	// visible tree keeps the exact same content-addressing invariant; staging
	// is a private workspace. See server_staging.go.
	mux.HandleFunc("PUT /objects/staging/{session}", s.putStaging)
	mux.HandleFunc("POST /objects/staging/{session}/finalize", s.finalizeStaging)
	mux.HandleFunc("DELETE /objects/staging/{session}", s.abortStaging)
	mux.HandleFunc("GET /health", s.health)
	return mux
}

// verify answers whether the bytes stored under key hash to key. 409 means the
// store is holding bytes that contradict their own address: the caller must
// re-publish the object (or restore it), and any reader that already trusted
// it may have used the wrong bytes.
// encodeJSON reports a response-encoding failure. The status line is already
// committed, so the handler cannot change the response; the log is the only
// actionable signal (and a client disconnect is not a server fault).
func encodeJSON(w http.ResponseWriter, payload any) {
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("objectstore: encode response: %v", err)
	}
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	check, err := s.store.Verify(key)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case errors.Is(err, store.ErrInvalidContentAddress):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
		return
	case errors.Is(err, store.ErrIntegrityViolation):
		w.WriteHeader(http.StatusConflict)
		encodeJSON(w, map[string]any{
			"ok":         false,
			"key":        key,
			"sha256":     check.SHA256,
			"size_bytes": check.SizeBytes,
			"reason":     check.Reason,
		})
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	encodeJSON(w, map[string]any{
		"ok":         true,
		"key":        key,
		"sha256":     check.SHA256,
		"size_bytes": check.SizeBytes,
	})
}

// openObject returns the object reader for key, or writes the mapped failure
// and reports false. GET and HEAD share one failure contract: an absent object
// is a 404, a malformed content address is the caller's 400, and anything else
// is this server's 500.
func (s *Server) openObject(w http.ResponseWriter, r *http.Request, key string) (io.ReadSeekCloser, int64, time.Time, bool) {
	reader, size, modTime, err := s.store.Get(key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
		return nil, 0, time.Time{}, false
	case errors.Is(err, store.ErrInvalidContentAddress):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, 0, time.Time{}, false
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return nil, 0, time.Time{}, false
	}
	return reader, size, modTime, true
}

func (s *Server) head(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	reader, size, _, ok := s.openObject(w, r, key)
	if !ok {
		return
	}
	reader.Close()
	touchIgnoringError(s, key)
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
}

// putReceiptVersion is the authoritative write acknowledgement emitted by a
// verifying store. A client that sees it may skip the post-PUT HEAD: the
// receipt is only written after PutReader has streamed, hashed, fsynced and
// atomically installed the bytes under this exact address.
const putReceiptVersion = "objectstore.receipt.v1"

type putReceipt struct {
	Version        string `json:"version"`
	SHA256         string `json:"sha256"`
	SizeBytes      int64  `json:"size_bytes"`
	CommittedAt    string `json:"committed_at"`
	StoreID        string `json:"store_id"`
	RetentionUntil string `json:"retention_until,omitempty"`
}

func objectStoreID() string {
	if id := strings.TrimSpace(os.Getenv("OBJECTSTORE_STORE_ID")); id != "" {
		return id
	}
	return "objectstore"
}

// putReceiptRetentionUntil reports the store's explicit retention horizon when
// the deployment declares one. Without that declaration the field is omitted:
// a receipt must not promise a lifetime the sweeper does not enforce.
func putReceiptRetentionUntil() string {
	raw := strings.TrimSpace(os.Getenv("OBJECTSTORE_RECEIPT_RETENTION_SECONDS"))
	if raw == "" {
		return ""
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 {
		return ""
	}
	return time.Now().UTC().Add(time.Duration(seconds) * time.Second).Format(time.RFC3339)
}

func (s *Server) put(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	// Cap PUT body: object store is trusted-network but unbounded streaming
	// after full write before Content-Length mismatch is detected is a
	// hardening gap. 5 GiB covers any rendered segment; anything larger is
	// a bug/attack. LimitReader ensures we fail fast instead of filling disk.
	const maxObjectBytes = 5 << 30
	r.Body = http.MaxBytesReader(w, r.Body, maxObjectBytes)
	if err := s.store.PutReader(key, r.Body, r.ContentLength); err != nil {
		http.Error(w, err.Error(), putErrorStatus(err))
		return
	}
	// The commit succeeded. Read the installed size and mtime from the store
	// rather than trusting ContentLength: a chunked upload has no declared
	// length, and the receipt must describe the bytes that were installed.
	installed, size, modTime, err := s.store.Get(key)
	if err != nil {
		http.Error(w, "object committed but receipt facts are unavailable: "+err.Error(), http.StatusInternalServerError)
		return
	}
	_ = installed.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	encodeJSON(w, putReceipt{
		Version:        putReceiptVersion,
		SHA256:         key,
		SizeBytes:      size,
		CommittedAt:    modTime.UTC().Format(time.RFC3339),
		StoreID:        objectStoreID(),
		RetentionUntil: putReceiptRetentionUntil(),
	})
}

// putErrorStatus maps a store write failure onto the status that describes WHO
// must act. A malformed key or content that disagrees with its address is the
// caller's mistake and must not be retried (400/422); an oversized body is
// rejected before it can fill the disk (413); everything else is this server's
// failure (500). Returning 5xx for a content mismatch — the historical
// behaviour — invited a producer to retry the same wrong bytes forever.
func putErrorStatus(err error) int {
	switch {
	case errors.Is(err, store.ErrInvalidContentAddress):
		return http.StatusBadRequest
	case errors.Is(err, store.ErrContentAddressMismatch):
		return http.StatusUnprocessableEntity
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusInternalServerError
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	// Stream, never buffer: the backend hands back a seekable reader (a file on
	// the disk adapter, a byte slice on the in-process one), and a multi-GB
	// rendered artifact must not become a per-request RAM spike.
	reader, _, modTime, ok := s.openObject(w, r, key)
	if !ok {
		return
	}
	defer reader.Close()
	// A successful read is the only proof an object is still in use. Refresh its
	// modification time (throttled) so the TTL/LRU sweeper keeps reused objects
	// warm and ages out the ones downloaded once. Best-effort by design: a
	// failed chtimes must never fail a download.
	touchIgnoringError(s, key)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, key, modTime, reader)
}

func touchIgnoringError(s *Server, key string) {
	if err := s.store.Touch(key); err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("objectstore: touch %s: %v", key, err)
	}
}

// deleteObject removes one object. It is idempotent (204 for an absent object)
// because the caller's intent is "this address must not exist anymore", and a
// retried post-job release must not fail on its own first success.
func (s *Server) deleteObject(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	if err := s.store.Delete(key); err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidContentAddress):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// health answers two questions in one request, because a probe that asks
// "are you up?" should not have to make a second call to ask "and which code
// and which contract am I talking to?":
//
//	build  the revision, executable digest and start time of THIS process
//	store  the addressing/verification guarantee this store implements
//
// The store block is a capability declaration, not a claim about the data:
// verify_on_write is true because the write path recomputes the digest, and
// verify_on_read is true because /verify and Scan exist. Neither says the
// bytes on disk are currently correct — that is what the verification surface
// is FOR, and asserting it here would be exactly the "looks verified, is not"
// failure the store was built to remove.
func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	payload := map[string]any{
		"status": "ok",
		"store":  s.store.Capabilities(),
	}
	if s.build != nil {
		identity := s.build()
		payload["build"] = identity
	}
	encodeJSON(w, payload)
}
