package model

import (
	"sort"
	"strings"
	"time"
)

// InventoryContractVersion is the version of the capability/inventory
// document the queue emits on GET /capabilities. Version 0 is the legacy
// shape (a bare JSON array of capability strings); version 1 is the versioned
// object the VeloxEditiingg #47 step-2 contract pins: issuing revisions,
// freshness bounds, codecs and the copy-only lane next to the capability
// union. The wire keys are mirrored by the producer parser
// (PipelineGen internal/platform/renderinggen.InventoryDocument): the two
// sides must move together in one contract change.
const InventoryContractVersion = 1

// CopyOnlyCapability is the capability name a worker advertises when its
// render lane is the zero-decode/zero-encode packet-copy path. The queue
// never grants it by hand: the worker derives it from its own effect catalog,
// so the inventory reports the mode only when a live worker actually proves
// it.
const CopyOnlyCapability = "finaljob.copy_only.v1"

// codecCapabilityPrefix marks capability names that advertise a decode/encode
// codec profile. They are surfaced verbatim in the inventory's codecs field.
const codecCapabilityPrefix = "codec."

// InventoryDocument is the versioned capability/inventory contract the queue
// serves. Every field except Capabilities is optional: a document must never
// invent a value it cannot prove, and the consumer treats a missing revision
// or freshness bound as "unknown", not as a default.
type InventoryDocument struct {
	// ContractVersion is InventoryContractVersion for this emitter.
	ContractVersion int `json:"contract_version"`
	// MasterRevision names the queue build that assembled this document.
	MasterRevision string `json:"master_revision,omitempty"`
	// WorkerRevision names the worker build whose advertised features feed
	// the document. When live workers disagree it is the OLDEST revision:
	// the inventory vouches for the least capable build in the fleet, never
	// for the newest one a preflight might then over-trust.
	WorkerRevision string `json:"worker_revision,omitempty"`
	// IssuedAt is the RFC3339 instant the document was assembled.
	IssuedAt string `json:"issued_at,omitempty"`
	// TTLSeconds is how long the consumer may trust this document before it
	// must re-read the inventory. It is the worker staleness window: past it
	// the liveness classification the union is built on is stale by
	// construction.
	TTLSeconds int `json:"ttl_seconds,omitempty"`
	// Codecs lists the decode/encode codec profiles live workers advertise
	// (capabilities carrying the codec. prefix, verbatim).
	Codecs []string `json:"codecs,omitempty"`
	// CopyOnly reports whether at least one live worker advertises the
	// packet-copy lane (CopyOnlyCapability).
	CopyOnly bool `json:"copy_only,omitempty"`
	// Capabilities is the union of features live workers advertise. It is
	// the same answer the legacy bare-array shape carried, so a consumer
	// reading only this field sees no change.
	Capabilities []string `json:"capabilities"`
}

// BuildInventoryDocument assembles the versioned inventory from the live
// workers. The caller MUST pass an already liveness-filtered set: a worker
// that is not live contributes nothing, because the inventory is what the
// running fleet proves, not what rows remember. A worker whose
// RenderingGenVersion is empty does not lower worker_revision: an unknown
// build must not masquerade as the oldest known one and silently widen the
// guarantee.
func BuildInventoryDocument(liveWorkers []Worker, ttlSeconds int, now time.Time) InventoryDocument {
	seen := make(map[string]struct{})
	capabilities := make([]string, 0)
	revisions := make([]string, 0)
	copyOnly := false
	for _, worker := range liveWorkers {
		for _, capability := range worker.Capabilities {
			name := strings.TrimSpace(capability)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			capabilities = append(capabilities, name)
			if name == CopyOnlyCapability {
				copyOnly = true
			}
		}
		if v := strings.TrimSpace(worker.RenderingGenVersion); v != "" {
			revisions = append(revisions, v)
		}
	}
	sort.Strings(capabilities)
	sort.Strings(revisions)
	codecs := make([]string, 0)
	for _, name := range capabilities {
		if strings.HasPrefix(name, codecCapabilityPrefix) {
			codecs = append(codecs, name)
		}
	}
	doc := InventoryDocument{
		ContractVersion: InventoryContractVersion,
		WorkerRevision:  oldestRevision(revisions),
		IssuedAt:        now.UTC().Format(time.RFC3339),
		TTLSeconds:      ttlSeconds,
		CopyOnly:        copyOnly,
		Capabilities:    capabilities,
	}
	if len(codecs) > 0 {
		doc.Codecs = codecs
	}
	return doc
}

// oldestRevision returns the lexicographically smallest non-empty revision:
// the conservative end of the fleet. An empty input yields "" (no worker
// proved a build at all).
func oldestRevision(revisions []string) string {
	if len(revisions) == 0 {
		return ""
	}
	return revisions[0]
}
