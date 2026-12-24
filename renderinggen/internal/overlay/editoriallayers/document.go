// Package editoriallayers is the renderer boundary of the editorial
// composition contract. It decodes a lowered `editorial_layers.v1` document and
// admits it, without touching the compile path: nothing in this package is
// called by the overlay compiler yet.
//
// The split matters. PipelineGen owns the composition schema and lowers it;
// this package owns only what a renderer can prove about the lowered document:
// roles it knows, a stable time order, one background, attachments that hang
// from an existing parent, callouts anchored on a real pin with a verified
// asset, and no duplicate date. Payload blocks (chart, map, summary, chapter)
// stay opaque here: their schema belongs to the producer, not to the renderer.
package editoriallayers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/timewindow"
)

const (
	// SchemaVersion is the lowered editorial layer document version.
	SchemaVersion = "editorial_layers.v1"

	// RoleBackground is the single canvas background layer.
	RoleBackground = "background"
	// RoleImage is an entity image.
	RoleImage = "image"
	// RolePhrase is an important phrase.
	RolePhrase = "phrase"
	// RoleChart is a typed chart composition.
	RoleChart = "chart"
	// RoleMap is a map composition; it owns the georeferenced canvas.
	RoleMap = "map"
	// RoleMapCallout is a photo card anchored to a pin.
	RoleMapCallout = "map_callout"
	// RoleSummary is a local micro summary.
	RoleSummary = "summary"
	// RoleChapter is the scene-opening chapter card.
	RoleChapter = "chapter"
	// RoleDate is a standalone date card.
	RoleDate = "date"
	// RoleMetric is a metric attached to a parent.
	RoleMetric = "metric"
	// RoleCaption is a caption attached to a parent.
	RoleCaption = "caption"

	// ZBackground is the reserved z-order of the background layer.
	ZBackground = -100
)

var (
	knownRoles = map[string]struct{}{
		RoleBackground: {}, RoleImage: {}, RolePhrase: {}, RoleChart: {},
		RoleMap: {}, RoleMapCallout: {}, RoleSummary: {}, RoleChapter: {},
		RoleDate: {}, RoleMetric: {}, RoleCaption: {},
	}
	attachmentRoles = map[string]struct{}{
		RoleDate: {}, RoleMetric: {}, RoleCaption: {},
	}
	calloutPlacements = map[string]struct{}{
		"": {}, "auto": {}, "left": {}, "right": {}, "above": {}, "below": {},
	}
	attachmentPlacements = map[string]struct{}{
		"": {}, "auto": {}, "left": {}, "right": {}, "above": {}, "below": {}, "badge": {},
	}
	hex64Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Document is one lowered editorial composition.
type Document struct {
	SchemaVersion string      `json:"schema_version"`
	CompositionID string      `json:"composition_id"`
	SceneID       string      `json:"scene_id"`
	Window        Window      `json:"window"`
	Background    *Background `json:"background,omitempty"`
	Layers        []Layer     `json:"layers"`
}

// Window is the composition extent on the canonical timeline.
type Window struct {
	StartUS    int64 `json:"start_us"`
	DurationUS int64 `json:"duration_us"`
}

// Valid reports whether the window is non-negative, non-empty and cannot
// overflow int64 at its end. This is the ONLY window validity rule.
func (w Window) Valid() bool {
	return timewindow.Span{StartUS: w.StartUS, DurationUS: w.DurationUS}.Valid()
}

// EndUS returns the exclusive end. Callers must have checked Valid(); if they
// have not, the second return is false and the value is 0.
func (w Window) EndUS() (int64, bool) {
	return timewindow.Span{StartUS: w.StartUS, DurationUS: w.DurationUS}.EndUS()
}

// Background is the producer's background policy, carried verbatim.
type Background struct {
	Mode           string       `json:"mode"`
	SourceMemberID string       `json:"source_member_id,omitempty"`
	Snapshot       *SnapshotRef `json:"snapshot,omitempty"`
	Persist        bool         `json:"persist,omitempty"`
}

// SnapshotRef is a content-addressed last-frame snapshot.
type SnapshotRef struct {
	AssetID string `json:"asset_id"`
	SHA256  string `json:"sha256"`
}

// AssetRef is a verified media identity.
type AssetRef struct {
	AssetID   string `json:"asset_id"`
	SHA256    string `json:"sha256,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// Layer is one layer intent. Payload blocks are opaque on purpose.
type Layer struct {
	LayerID       string          `json:"layer_id"`
	MemberID      string          `json:"member_id,omitempty"`
	Role          string          `json:"role"`
	StartUS       int64           `json:"start_us"`
	DurationUS    int64           `json:"duration_us"`
	Z             int             `json:"z"`
	MotionID      string          `json:"motion_id,omitempty"`
	LinkGroup     string          `json:"link_group,omitempty"`
	LinkOrder     int             `json:"link_order,omitempty"`
	Hold          string          `json:"hold,omitempty"`
	Persistent    bool            `json:"persistent,omitempty"`
	ParentLayerID string          `json:"parent_layer_id,omitempty"`
	AnchorPinID   string          `json:"anchor_pin_id,omitempty"`
	Asset         *AssetRef       `json:"asset,omitempty"`
	Text          string          `json:"text,omitempty"`
	Lane          string          `json:"lane,omitempty"`
	Position      string          `json:"position,omitempty"`
	DateValue     string          `json:"date_value,omitempty"`
	Chapter       json.RawMessage `json:"chapter,omitempty"`
	Chart         json.RawMessage `json:"chart,omitempty"`
	Map           json.RawMessage `json:"map,omitempty"`
	Summary       json.RawMessage `json:"summary,omitempty"`
}

// Error is one renderer admission rejection.
type Error struct {
	Code    string
	LayerID string
	Detail  string
}

// Error implements error.
func (e *Error) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("%s at layer %s", e.Code, e.LayerID)
	}
	return fmt.Sprintf("%s at layer %s: %s", e.Code, e.LayerID, e.Detail)
}

// Admission codes.
const (
	CodeUnsupportedSchema      = "layers_unsupported_schema"
	CodeUnknownField           = "layers_unknown_field"
	CodeMissingField           = "layers_missing_field"
	CodeInvalidWindow          = "layers_invalid_window"
	CodeDuplicateLayer         = "layers_duplicate_id"
	CodeUnknownRole            = "layers_unknown_role"
	CodeOutsideWindow          = "layers_outside_window"
	CodeUnordered              = "layers_unordered"
	CodeBackgroundConflict     = "layers_background_conflict"
	CodeBackgroundZ            = "layers_background_z"
	CodeOrphanAttachment       = "layers_orphan_attachment"
	CodeCalloutUnanchored      = "layers_callout_unanchored"
	CodeCalloutDuplicate       = "layers_callout_duplicate"
	CodeCalloutAssetUnverified = "layers_callout_asset_unverified"
	CodeCalloutMotionMissing   = "layers_callout_motion_missing"
	CodeCalloutPlacement       = "layers_callout_placement"
	CodeAttachmentPlacement    = "layers_attachment_placement"
	CodeMapChainForbidden      = "layers_map_chain_forbidden"
	CodePayloadMissing         = "layers_payload_missing"
	CodeDuplicateDate          = "layers_duplicate_date"
	CodeChapterWindow          = "layers_chapter_window"
)

// Decode strictly decodes a lowered layer document. An unknown field is an
// error so a producer-only field cannot appear without a renderer decision.
func Decode(raw []byte) (*Document, error) {
	var header struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, fmt.Errorf("decode layer header: %w", err)
	}
	if header.SchemaVersion != SchemaVersion {
		return nil, &Error{Code: CodeUnsupportedSchema, Detail: header.SchemaVersion}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var document Document
	if err := decoder.Decode(&document); err != nil {
		return nil, &Error{Code: CodeUnknownField, Detail: err.Error()}
	}
	return &document, nil
}

// Plan is an admitted document plus the counts the renderer schedules with.
type Plan struct {
	Document *Document
	// RoleCounts is the number of admitted layers per role.
	RoleCounts map[string]int
	// Attachments maps a parent layer id to the attachment layer ids that hang
	// from it.
	Attachments map[string][]string
	// Callouts maps a pin id to the callout layer id anchored on it.
	Callouts map[string]string
}

// Admit decodes and admits a lowered layer document.
func Admit(raw []byte) (*Plan, error) {
	document, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	return document.Admit()
}

// Admit validates the document and returns the renderer plan.
//
// The stages are named so one admission rule can change without re-reading the
// whole function: the document header, the envelope every layer shares (id,
// role, timing, order) and one gate per role family. The ORDER is the
// observable contract — callers depend on the FIRST rejection — and each
// extracted gate keeps the position it had in the original switch.
func (d *Document) Admit() (*Plan, error) {
	if err := d.admitHeader(); err != nil {
		return nil, err
	}
	state := &admission{
		document: d,
		plan: &Plan{
			Document:    d,
			RoleCounts:  make(map[string]int, len(d.Layers)),
			Attachments: make(map[string][]string),
			Callouts:    make(map[string]string),
		},
		seen:    make(map[string]struct{}, len(d.Layers)),
		roles:   make(map[string]struct{}, len(d.Layers)),
		mapPins: make(map[string]struct{}),
	}
	for index, layer := range d.Layers {
		if err := state.admitLayer(index, layer); err != nil {
			return nil, err
		}
	}
	if state.standaloneDate != "" && hasAttachmentDate(d.Layers) {
		return nil, &Error{Code: CodeDuplicateDate, LayerID: state.standaloneDate}
	}
	return state.plan, nil
}

// admitHeader is the document identity and window gate.
func (d *Document) admitHeader() error {
	if d == nil {
		return &Error{Code: CodeMissingField, Detail: "document"}
	}
	if strings.TrimSpace(d.CompositionID) == "" {
		return &Error{Code: CodeMissingField, Detail: "composition_id"}
	}
	if strings.TrimSpace(d.SceneID) == "" {
		return &Error{Code: CodeMissingField, Detail: "scene_id"}
	}
	if !d.Window.Valid() {
		return &Error{Code: CodeInvalidWindow, Detail: fmt.Sprintf("start=%d duration=%d", d.Window.StartUS, d.Window.DurationUS)}
	}
	return nil
}

// admission is the state one Admit pass accumulates: the plan under
// construction plus the sets later layers are checked against.
type admission struct {
	document       *Document
	plan           *Plan
	seen           map[string]struct{}
	roles          map[string]struct{}
	mapPins        map[string]struct{}
	backgrounds    int
	standaloneDate string
	previousStart  int64
	previousZ      int
}

// admitLayer validates the envelope every layer shares, then dispatches to the
// role gate. RoleCounts is incremented only after the gate accepts, so a
// rejected layer never contributes to the returned plan.
func (a *admission) admitLayer(index int, layer Layer) error {
	layerID := strings.TrimSpace(layer.LayerID)
	if layerID == "" {
		return &Error{Code: CodeMissingField, Detail: fmt.Sprintf("layers[%d].layer_id", index)}
	}
	if _, duplicate := a.seen[layerID]; duplicate {
		return &Error{Code: CodeDuplicateLayer, LayerID: layerID}
	}
	a.seen[layerID] = struct{}{}
	if _, ok := knownRoles[layer.Role]; !ok {
		return &Error{Code: CodeUnknownRole, LayerID: layerID, Detail: layer.Role}
	}
	a.roles[layer.Role] = struct{}{}
	layerSpan := timewindow.Span{StartUS: layer.StartUS, DurationUS: layer.DurationUS}
	if !layerSpan.Valid() {
		return &Error{Code: CodeInvalidWindow, LayerID: layerID, Detail: fmt.Sprintf("duration=%d", layer.DurationUS)}
	}
	layerEnd, _ := layerSpan.EndUS()
	windowEnd, _ := a.document.Window.EndUS()
	if layer.StartUS < a.document.Window.StartUS || layerEnd > windowEnd {
		return &Error{Code: CodeOutsideWindow, LayerID: layerID}
	}
	if index > 0 && (layer.StartUS < a.previousStart || layer.StartUS == a.previousStart && layer.Z < a.previousZ) {
		return &Error{Code: CodeUnordered, LayerID: layerID, Detail: "layers must be ordered by (start_us, z, layer_id)"}
	}
	a.previousStart, a.previousZ = layer.StartUS, layer.Z
	if err := a.admitRole(layerID, layer); err != nil {
		return err
	}
	a.plan.RoleCounts[layer.Role]++
	return nil
}

// admitRole is the per-family dispatch. The default is unreachable because
// knownRoles rejected anything else, and returning nil preserves the original
// switch's fall-through to the role count.
func (a *admission) admitRole(layerID string, layer Layer) error {
	switch layer.Role {
	case RoleBackground:
		return a.admitBackground(layerID, layer)
	case RoleImage, RolePhrase, RoleChart, RoleMap, RoleSummary:
		return a.admitPayloadLayer(layerID, layer)
	case RoleMapCallout:
		return a.admitMapCallout(layerID, layer)
	case RoleChapter:
		return a.admitChapter(layerID, layer)
	case RoleDate, RoleMetric, RoleCaption:
		return a.admitAttachment(layerID, layer)
	default:
		return nil
	}
}

func (a *admission) admitBackground(layerID string, layer Layer) error {
	a.backgrounds++
	if a.backgrounds > 1 {
		return &Error{Code: CodeBackgroundConflict, LayerID: layerID}
	}
	if layer.Z != ZBackground {
		return &Error{Code: CodeBackgroundZ, LayerID: layerID, Detail: fmt.Sprintf("z=%d", layer.Z)}
	}
	if layer.Asset != nil && !VerifiedAsset(layer.Asset) {
		return &Error{Code: CodeCalloutAssetUnverified, LayerID: layerID, Detail: "background asset"}
	}
	return nil
}

func (a *admission) admitPayloadLayer(layerID string, layer Layer) error {
	if err := requirePayload(layer); err != nil {
		return err
	}
	if layer.Role == RoleMap {
		pins, err := mapPinIDs(layer.Map)
		if err != nil {
			return &Error{Code: CodePayloadMissing, LayerID: layerID, Detail: "invalid map pin payload: " + err.Error()}
		}
		for pinID := range pins {
			a.mapPins[pinID] = struct{}{}
		}
	}
	if layer.Role == RoleMap && layer.LinkGroup != "" {
		return &Error{Code: CodeMapChainForbidden, LayerID: layerID, Detail: layer.LinkGroup}
	}
	return nil
}

func (a *admission) admitMapCallout(layerID string, layer Layer) error {
	if strings.TrimSpace(layer.AnchorPinID) == "" {
		return &Error{Code: CodeCalloutUnanchored, LayerID: layerID}
	}
	if !VerifiedImageAsset(layer.Asset) {
		return &Error{Code: CodeCalloutAssetUnverified, LayerID: layerID}
	}
	if strings.TrimSpace(layer.MotionID) == "" || strings.TrimSpace(layer.MotionID) != layer.MotionID {
		return &Error{Code: CodeCalloutMotionMissing, LayerID: layerID, Detail: "a declared callout choreography is required"}
	}
	if _, ok := calloutPlacements[layer.Position]; !ok {
		return &Error{Code: CodeCalloutPlacement, LayerID: layerID, Detail: layer.Position}
	}
	if _, ok := a.roles[RoleMap]; !ok {
		return &Error{Code: CodeCalloutUnanchored, LayerID: layerID, Detail: "callout without a map layer"}
	}
	if _, ok := a.mapPins[layer.AnchorPinID]; !ok {
		return &Error{Code: CodeCalloutUnanchored, LayerID: layerID, Detail: "unknown pin " + layer.AnchorPinID}
	}
	if _, duplicate := a.plan.Callouts[layer.AnchorPinID]; duplicate {
		return &Error{Code: CodeCalloutDuplicate, LayerID: layerID, Detail: layer.AnchorPinID}
	}
	a.plan.Callouts[layer.AnchorPinID] = layerID
	return nil
}

func (a *admission) admitChapter(layerID string, layer Layer) error {
	if len(layer.Chapter) == 0 {
		return &Error{Code: CodePayloadMissing, LayerID: layerID, Detail: "chapter"}
	}
	if layer.StartUS != a.document.Window.StartUS {
		return &Error{Code: CodeChapterWindow, LayerID: layerID, Detail: "a chapter opens its composition"}
	}
	return nil
}

func (a *admission) admitAttachment(layerID string, layer Layer) error {
	if layer.Role == RoleDate && strings.TrimSpace(layer.ParentLayerID) == "" {
		// A standalone date card is not an attachment: it keeps its own window
		// and has no parent. The duplicate-date check runs once at the end.
		a.standaloneDate = layerID
		return nil
	}
	if strings.TrimSpace(layer.ParentLayerID) == "" {
		return &Error{Code: CodeOrphanAttachment, LayerID: layerID, Detail: "attachment without parent"}
	}
	if _, ok := attachmentPlacements[layer.Position]; !ok {
		return &Error{Code: CodeAttachmentPlacement, LayerID: layerID, Detail: layer.Position}
	}
	if _, ok := a.seen[layer.ParentLayerID]; !ok {
		// The parent must appear earlier: layers are time ordered and a child
		// never precedes its own parent.
		return &Error{Code: CodeOrphanAttachment, LayerID: layerID, Detail: layer.ParentLayerID}
	}
	a.plan.Attachments[layer.ParentLayerID] = append(a.plan.Attachments[layer.ParentLayerID], layerID)
	return nil
}

func requirePayload(layer Layer) error {
	switch layer.Role {
	case RoleChart:
		if len(layer.Chart) == 0 {
			return &Error{Code: CodePayloadMissing, LayerID: layer.LayerID, Detail: "chart"}
		}
	case RoleMap:
		if len(layer.Map) == 0 {
			return &Error{Code: CodePayloadMissing, LayerID: layer.LayerID, Detail: "map"}
		}
	case RoleSummary:
		if len(layer.Summary) == 0 {
			return &Error{Code: CodePayloadMissing, LayerID: layer.LayerID, Detail: "summary"}
		}
	}
	return nil
}

func hasAttachmentDate(layers []Layer) bool {
	for _, layer := range layers {
		if layer.Role == RoleDate && layer.ParentLayerID != "" {
			return true
		}
	}
	return false
}

func mapPinIDs(raw json.RawMessage) (map[string]struct{}, error) {
	var payload struct {
		Pins []json.RawMessage `json:"pins"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	ids := make(map[string]struct{}, len(payload.Pins))
	for index, rawPin := range payload.Pins {
		var pin struct {
			ID    string `json:"id"`
			PinID string `json:"pin_id"`
		}
		if err := json.Unmarshal(rawPin, &pin); err != nil {
			return nil, fmt.Errorf("pins[%d]: %w", index, err)
		}
		id := pin.PinID
		if id == "" {
			id = pin.ID
		}
		if strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) {
			return nil, fmt.Errorf("pins[%d] requires a non-empty trimmed id", index)
		}
		if _, duplicate := ids[id]; duplicate {
			return nil, fmt.Errorf("pins[%d] duplicates id %q", index, id)
		}
		ids[id] = struct{}{}
	}
	return ids, nil
}

// VerifiedAsset is the ONE rule for "this asset reference identifies real,
// content-addressed bytes": a non-empty id and a 64-hex digest. Exported for the
// same reason as VerifiedImageAsset: the semantic compiler gates callout assets
// before they reach this package and used `len(SHA256) == 64`, which accepts 64
// characters that are not a digest at all.
func VerifiedAsset(asset *AssetRef) bool {
	if asset == nil {
		return false
	}
	return strings.TrimSpace(asset.AssetID) != "" && hex64Pattern.MatchString(asset.SHA256)
}

// VerifiedImageAsset is the ONE rule for "this asset reference may be used as
// an image": a non-empty id, a real 64-hex content digest, and an image media
// type. It is exported because the semantic compiler's editorial lowering
// gates callout assets before they ever reach this package, and it used to
// re-implement the rule with `len(SHA256) == 64` and an `image/` prefix test.
// Those two spellings disagree on two real inputs — a 64-character NON-hex
// digest, and the bare `image` media type this package accepts — so a plan
// could pass the first gate and fail (or pass) the second for reasons that had
// nothing to do with the render. One predicate, both call sites.
func VerifiedImageAsset(asset *AssetRef) bool {
	if !VerifiedAsset(asset) {
		return false
	}
	mediaType := strings.ToLower(strings.TrimSpace(asset.MediaType))
	return mediaType == "image" || strings.HasPrefix(mediaType, "image/")
}
