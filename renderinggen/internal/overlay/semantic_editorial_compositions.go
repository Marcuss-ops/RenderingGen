package overlay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

const editorialCompositionSchemaV1 = "editorial_composition.v1"
const editorialSummaryMotionID = "phrase_apple_clean_25_opacity_soft_reveal"

type editorialCompositionWire struct {
	SchemaVersion string                       `json:"schema_version"`
	CompositionID string                       `json:"composition_id"`
	SceneID       string                       `json:"scene_id"`
	Window        editorialCompositionWindow   `json:"window"`
	Background    json.RawMessage              `json:"background,omitempty"`
	Chapter       json.RawMessage              `json:"chapter,omitempty"`
	Members       []editorialCompositionMember `json:"members"`
}

type editorialCompositionWindow struct {
	StartUS    int64 `json:"start_us"`
	DurationUS int64 `json:"duration_us"`
}

type editorialCompositionMember struct {
	MemberID    string                      `json:"member_id"`
	Kind        string                      `json:"kind"`
	StartUS     int64                       `json:"start_us"`
	DurationUS  int64                       `json:"duration_us"`
	Z           int                         `json:"z,omitempty"`
	MotionID    string                      `json:"motion_id,omitempty"`
	Persistent  bool                        `json:"persistent,omitempty"`
	Link        *editorialLinkWire          `json:"link,omitempty"`
	EntityID    string                      `json:"entity_id,omitempty"`
	Label       string                      `json:"label,omitempty"`
	Asset       *editorialAssetWire         `json:"asset,omitempty"`
	Attachments []editorialAttachmentWire   `json:"attachments,omitempty"`
	MapType     string                      `json:"map_type,omitempty"`
	Pins        []editorialMapPinWire       `json:"pins,omitempty"`
	Reveal      string                      `json:"reveal,omitempty"`
	Points      []editorialCompositionPoint `json:"points,omitempty"`
}

type editorialLinkWire struct {
	GroupID string `json:"group_id"`
	Order   int    `json:"order"`
	Hold    string `json:"hold"`
}

type editorialAssetWire struct {
	AssetID   string `json:"asset_id"`
	SHA256    string `json:"sha256,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type editorialMapPinWire struct {
	PinID     string                   `json:"pin_id"`
	Label     string                   `json:"label,omitempty"`
	Latitude  float64                  `json:"latitude"`
	Longitude float64                  `json:"longitude"`
	LOD       string                   `json:"lod,omitempty"`
	Callout   *editorialMapCalloutWire `json:"callout,omitempty"`
}

type editorialMapCalloutWire struct {
	Kind         string                 `json:"kind"`
	Asset        *editorialAssetWire    `json:"asset,omitempty"`
	Connector    string                 `json:"connector,omitempty"`
	Placement    string                 `json:"placement,omitempty"`
	Choreography string                 `json:"choreography,omitempty"`
	Evidence     *editorialEvidenceWire `json:"evidence,omitempty"`
	// Width and Height are the photo card's authored box. Both empty keeps the
	// historical 220x140 card; one empty is a half-specified box and fails.
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
	// StartUS and DurationUS are the callout's own window on the plan timeline.
	// Both empty keeps the historical map-item window; one empty is a
	// half-specified interval and fails.
	StartUS    int64 `json:"start_us,omitempty"`
	DurationUS int64 `json:"duration_us,omitempty"`
}

type editorialMapCallout struct {
	PinID     string
	Asset     editorialAssetWire
	Placement string
	MotionID  string
	Width     float64
	Height    float64
	// StartUS and DurationUS are zero when the callout inherits the map item
	// window: the lowering converts them only when the producer authored them.
	StartUS    int64
	DurationUS int64
}

type editorialEvidenceWire struct {
	Text       string `json:"text"`
	StartUS    int64  `json:"start_us,omitempty"`
	DurationUS int64  `json:"duration_us,omitempty"`
}

type editorialAttachmentWire struct {
	AttachmentID string `json:"attachment_id,omitempty"`
	Role         string `json:"role"`
	Value        string `json:"value"`
	Unit         string `json:"unit,omitempty"`
	Position     string `json:"position,omitempty"`
	MotionID     string `json:"motion_id,omitempty"`
	// StartUS and DurationUS are the attachment's own window. Both empty
	// inherits the member window; an authored window must stay inside the
	// parent image, so an attachment can appear later or vanish earlier than
	// the picture it hangs from.
	StartUS    int64 `json:"start_us,omitempty"`
	DurationUS int64 `json:"duration_us,omitempty"`
}

type editorialCompositionPoint struct {
	Text       string `json:"text"`
	StartUS    int64  `json:"start_us"`
	DurationUS int64  `json:"duration_us"`
}

// expandEditorialCompositions lowers planner-certified progressive summaries
// into ordinary phrase items and a progressive_reveal group. From that point
// onward the established semantic compiler owns timing, motion selection,
// layout and Chronon layer generation.
func expandEditorialCompositions(src *semanticPlan) error {
	if src == nil || len(src.EditorialCompositions) == 0 {
		return nil
	}
	if src.FPSNum <= 0 || src.FPSDen <= 0 {
		return fmt.Errorf("overlay: editorial_compositions require a positive frame rate")
	}
	itemIDs := make(map[string]struct{}, len(src.Items))
	for _, item := range src.Items {
		itemIDs[item.ID] = struct{}{}
	}
	groupIDs := make(map[string]struct{}, len(src.AnimationGroups))
	for _, group := range src.AnimationGroups {
		groupIDs[group.ID] = struct{}{}
	}
	for compositionIndex, raw := range src.EditorialCompositions {
		var composition editorialCompositionWire
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&composition); err != nil {
			return fmt.Errorf("overlay: editorial_compositions[%d] decode: %w", compositionIndex, err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return fmt.Errorf("overlay: editorial_compositions[%d] must contain one JSON value", compositionIndex)
		}
		if len(composition.Members) == 1 && composition.Members[0].Kind == "entity" {
			if err := attachEditorialEntityData(src, composition); err != nil {
				return fmt.Errorf("overlay: editorial_compositions[%d]: %w", compositionIndex, err)
			}
			continue
		}
		if len(composition.Members) == 1 && composition.Members[0].Kind == "map" {
			if err := attachEditorialMapCallouts(src, composition); err != nil {
				return fmt.Errorf("overlay: editorial_compositions[%d]: %w", compositionIndex, err)
			}
			continue
		}
		if err := validateEditorialSummary(composition); err != nil {
			return fmt.Errorf("overlay: editorial_compositions[%d]: %w", compositionIndex, err)
		}
		groupID, itemIDsForGroup, members, startMS, endMS, err := lowerEditorialSummary(src, composition)
		if err != nil {
			return fmt.Errorf("overlay: editorial_compositions[%d]: %w", compositionIndex, err)
		}
		if _, duplicate := groupIDs[groupID]; duplicate {
			return fmt.Errorf("overlay: editorial_compositions[%d] duplicates animation group %q", compositionIndex, groupID)
		}
		groupIDs[groupID] = struct{}{}
		for _, item := range members {
			if _, duplicate := itemIDs[item.ID]; duplicate {
				return fmt.Errorf("overlay: editorial_compositions[%d] generated duplicate item id %q", compositionIndex, item.ID)
			}
			itemIDs[item.ID] = struct{}{}
			src.Items = append(src.Items, item)
		}
		groupMembers := make([]semanticAnimationGroupMember, len(members))
		for i, item := range members {
			groupMembers[i] = semanticAnimationGroupMember{
				ItemID:   itemIDsForGroup[i],
				Role:     AnimationGroupRolePhrase,
				MotionID: editorialSummaryMotionID,
				OffsetMS: int64Pointer(item.StartMS - startMS),
			}
		}
		src.AnimationGroups = append(src.AnimationGroups, semanticAnimationGroup{
			ID:             groupID,
			StartMS:        startMS,
			EndMS:          endMS,
			ChoreographyID: AnimationGroupChoreographyProgressiveReveal,
			Members:        groupMembers,
		})
	}
	return nil
}

// validateEditorialEnvelope is the ONE rule for the composition envelope: the
// v1 schema, a non-empty composition and scene identity, and a positive window
// whose end cannot overflow. Every editorial lowering below — summary, map
// callout, entity attachment — admits exactly this envelope, so it is stated
// here once instead of being restated per lowering (which is how three copies
// came to exist, each free to drift from the others).
func validateEditorialEnvelope(composition editorialCompositionWire) error {
	if composition.SchemaVersion != editorialCompositionSchemaV1 ||
		strings.TrimSpace(composition.CompositionID) == "" ||
		strings.TrimSpace(composition.SceneID) == "" ||
		composition.Window.StartUS < 0 ||
		composition.Window.DurationUS <= 0 ||
		composition.Window.StartUS > maxInt64()-composition.Window.DurationUS {
		return fmt.Errorf("requires schema_version %q, composition_id, scene_id, and a positive non-overflowing window", editorialCompositionSchemaV1)
	}
	return nil
}

// mapCalloutConnectorSupported lists the connector names the contract publishes.
// PipelineGen's canonical name is `leader_line` (ConnectorLeader); `leader` is
// the first draft's spelling and stays admitted because plans authored against
// it are still valid. Both draw the same leader — the lowering emits the tracks
// unconditionally — so admitting both cannot change a render.
func mapCalloutConnectorSupported(connector string) bool {
	switch connector {
	case "", "leader", "leader_line":
		return true
	default:
		return false
	}
}

func attachEditorialMapCallouts(src *semanticPlan, composition editorialCompositionWire) error {
	if err := validateEditorialEnvelope(composition); err != nil {
		return fmt.Errorf("map callout composition %w", err)
	}
	member := composition.Members[0]
	if strings.TrimSpace(member.MemberID) == "" || member.StartUS < composition.Window.StartUS || member.DurationUS <= 0 ||
		member.StartUS > maxInt64()-member.DurationUS || member.StartUS+member.DurationUS > composition.Window.StartUS+composition.Window.DurationUS ||
		len(composition.Background) > 0 || len(composition.Chapter) > 0 || member.Link != nil || member.Persistent || member.Z != 0 || len(member.Pins) == 0 {
		return fmt.Errorf("map callout member requires bounded identity, no unsupported composition fields, and callout pins")
	}
	var item *semanticItem
	for index := range src.Items {
		if src.Items[index].ID == member.MemberID {
			item = &src.Items[index]
			break
		}
	}
	if item == nil || item.Map == nil || item.Kind != string(KindMap) {
		return fmt.Errorf("map callout member %q does not identify an existing map item", member.MemberID)
	}
	if item.SceneID != composition.SceneID {
		return fmt.Errorf("map callout member %q belongs to scene %q, not %q", member.MemberID, item.SceneID, composition.SceneID)
	}
	// itemWindowUS is the compiler's canonical item window (semantic_helpers.go):
	// this gate previously reconstructed it inline, resolving the microsecond
	// and millisecond fields independently, so a partially-populated item could
	// be gated against a window no other pass used.
	//
	// The member window is already known to be a real interval: the gate above
	// rejected a non-positive duration_us and any end_us that would overflow. So
	// a map window that is empty or inverted cannot slip through these two
	// comparisons: if the member starts at or after mapStartUS and ends at or
	// before mapEndUS, then mapEndUS > mapStartUS follows, and the same error
	// is returned. An explicit `mapEndUS <= mapStartUS` term would restate that.
	mapStartUS, mapEndUS := itemWindowUS(*item)
	if member.StartUS < mapStartUS || member.StartUS+member.DurationUS > mapEndUS {
		return fmt.Errorf("map callout member %q escapes its map item timing", member.MemberID)
	}
	pins := make(map[string]SemanticMapPin, len(item.Map.Pins))
	for _, pin := range item.Map.Pins {
		pins[pin.ID] = pin
	}
	seen := make(map[string]struct{}, len(member.Pins))
	accepted := make([]editorialMapCallout, 0, len(member.Pins))
	for _, pin := range member.Pins {
		if pin.Callout == nil {
			continue
		}
		actual, ok := pins[pin.PinID]
		if !ok {
			return fmt.Errorf("map callout references undeclared pin %q", pin.PinID)
		}
		if _, duplicate := seen[pin.PinID]; duplicate {
			return fmt.Errorf("map pin %q has duplicate callouts", pin.PinID)
		}
		seen[pin.PinID] = struct{}{}
		callout := pin.Callout
		if pin.Latitude != actual.Latitude || pin.Longitude != actual.Longitude {
			return fmt.Errorf("map callout pin %q coordinates differ from the verified map pin", pin.PinID)
		}
		// The callout names the asset; its identity rule is the canonical
		// one rather than `len(SHA256) == 64` restated here. The media type
		// stays out of this gate on purpose: the verified parent asset_ref
		// below is where the compiler knows the type, and requiring the wire
		// to repeat it would reject plans that are valid today.
		calloutAsset := editoriallayers.AssetRef{}
		if callout.Asset != nil {
			calloutAsset = editoriallayers.AssetRef{AssetID: callout.Asset.AssetID, SHA256: callout.Asset.SHA256, MediaType: callout.Asset.MediaType}
		}
		if callout.Kind != "photo" || !editoriallayers.VerifiedAsset(&calloutAsset) ||
			!mapCalloutConnectorSupported(callout.Connector) || (callout.Placement != "" && callout.Placement != "auto" && callout.Placement != "left" && callout.Placement != "right" && callout.Placement != "above" && callout.Placement != "below") || strings.TrimSpace(callout.Choreography) == "" {
			return fmt.Errorf("map pin %q has an incomplete or unsupported photo callout", pin.PinID)
		}
		if !motionAdmitsTarget(callout.Choreography, TargetImage) {
			return fmt.Errorf("map pin %q choreography %q does not admit an image callout", pin.PinID, callout.Choreography)
		}
		width, height := editorialMapCalloutDefaultWidth, editorialMapCalloutDefaultHeight
		if callout.Width != 0 || callout.Height != 0 {
			width, height = callout.Width, callout.Height
			if width < editorialMapCalloutMinWidth || height < editorialMapCalloutMinHeight ||
				width > float64(src.Width)/2 || height > float64(src.Height)/2 {
				return fmt.Errorf("map pin %q callout box %gx%g is outside %gx%g..half canvas", pin.PinID, width, height, editorialMapCalloutMinWidth, editorialMapCalloutMinHeight)
			}
		}
		calloutStartUS, calloutDurationUS := int64(0), int64(0)
		if callout.StartUS != 0 || callout.DurationUS != 0 {
			calloutStartUS, calloutDurationUS = callout.StartUS, callout.DurationUS
			if calloutStartUS < 0 || calloutDurationUS <= 0 || calloutStartUS > maxInt64()-calloutDurationUS {
				return fmt.Errorf("map pin %q callout window needs start_us >= 0 and duration_us > 0", pin.PinID)
			}
			if calloutStartUS < mapStartUS || calloutStartUS+calloutDurationUS > mapEndUS {
				return fmt.Errorf("map pin %q callout timing escapes its map item window", pin.PinID)
			}
		}
		// The parent's asset_ref is the verified record: it must carry the same
		// content digest and BE an image, decided by the shared predicate (whose
		// media-type rule also accepts the bare `image` form) rather than by an
		// `image/` prefix test that lived only here.
		verified := false
		for _, ref := range item.Assets {
			candidate := editoriallayers.AssetRef{AssetID: ref.ID, SHA256: ref.SHA256, MediaType: ref.MediaType}
			if ref.ID == callout.Asset.AssetID && strings.EqualFold(ref.SHA256, callout.Asset.SHA256) && editoriallayers.VerifiedImageAsset(&candidate) {
				verified = true
				break
			}
		}
		if !verified {
			return fmt.Errorf("map pin %q callout asset does not match a verified map item asset_ref", pin.PinID)
		}
		accepted = append(accepted, editorialMapCallout{PinID: pin.PinID, Asset: *callout.Asset, Placement: callout.Placement, MotionID: callout.Choreography,
			Width: width, Height: height, StartUS: calloutStartUS, DurationUS: calloutDurationUS})
	}
	if len(accepted) == 0 {
		return fmt.Errorf("map callout composition has no callouts")
	}
	if src.editorialMapCallouts == nil {
		src.editorialMapCallouts = make(map[string][]editorialMapCallout)
	}
	if _, duplicate := src.editorialMapCallouts[member.MemberID]; duplicate {
		return fmt.Errorf("map %q has more than one callout composition", member.MemberID)
	}
	src.editorialMapCallouts[member.MemberID] = accepted
	return nil
}

func attachEditorialEntityData(src *semanticPlan, composition editorialCompositionWire) error {
	if err := validateEditorialEnvelope(composition); err != nil {
		return fmt.Errorf("entity attachment composition %w", err)
	}
	member := composition.Members[0]
	if len(composition.Background) > 0 || len(composition.Chapter) > 0 || member.Link != nil || member.Persistent || member.Z != 0 {
		return fmt.Errorf("entity attachment composition includes a background, chapter, link, persistence, or z-order that this lowering cannot preserve")
	}
	windowEnd := composition.Window.StartUS + composition.Window.DurationUS
	if strings.TrimSpace(member.MemberID) == "" || strings.TrimSpace(member.EntityID) == "" || member.StartUS < composition.Window.StartUS ||
		member.DurationUS <= 0 || member.StartUS > maxInt64()-member.DurationUS || member.StartUS+member.DurationUS > windowEnd || len(member.Attachments) == 0 {
		return fmt.Errorf("entity attachment member requires identity, bounded timing, and at least one attachment")
	}
	parentIndex := -1
	for index := range src.Items {
		if src.Items[index].ID == member.MemberID {
			parentIndex = index
			break
		}
	}
	if parentIndex < 0 {
		return fmt.Errorf("entity attachment member %q does not identify an existing semantic image item", member.MemberID)
	}
	parent := src.Items[parentIndex]
	if parent.SceneID != "" && parent.SceneID != composition.SceneID {
		return fmt.Errorf("entity attachment member %q belongs to scene %q, not %q", member.MemberID, parent.SceneID, composition.SceneID)
	}
	parentEntityID := strings.TrimSpace(parent.EntityID)
	if parent.EntityRef != nil {
		if parentEntityID == "" {
			parentEntityID = strings.TrimSpace(parent.EntityRef.EntityID)
		}
		if parentEntityID == "" {
			parentEntityID = strings.TrimSpace(parent.EntityRef.CanonicalEntityID)
		}
	}
	// member.EntityID is non-empty by the gate above, so an unresolved parent
	// identity (parentEntityID == "") can never equal it: the comparison alone
	// already rejects it with this same error, and a separate emptiness term
	// would restate the comparison.
	if parentEntityID != member.EntityID {
		return fmt.Errorf("entity attachment member %q does not match its parent's verified entity identity", member.MemberID)
	}
	if member.MotionID != "" && member.MotionID != parent.MotionID {
		return fmt.Errorf("entity attachment member %q motion differs from the active parent item", member.MemberID)
	}
	if member.Label != "" && member.Label != parent.Text {
		return fmt.Errorf("entity attachment member %q label differs from the active parent item", member.MemberID)
	}
	if member.Asset != nil {
		matched := false
		for _, ref := range parent.Assets {
			if ref.ID == member.Asset.AssetID && (member.Asset.SHA256 == "" || strings.EqualFold(ref.SHA256, member.Asset.SHA256)) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("entity attachment member %q asset does not match the verified parent image", member.MemberID)
		}
	}
	// As in the map gate: the member window is known non-empty and non-
	// overflowing, so a degenerate parent window is always caught by the
	// containment comparisons below with this same error.
	parentStartUS, parentEndUS := itemWindowUS(parent)
	if member.StartUS < parentStartUS || member.StartUS+member.DurationUS > parentEndUS {
		return fmt.Errorf("entity attachment member %q escapes its parent image timing", member.MemberID)
	}
	if len(parent.Assets) == 0 && len(parent.ImageLayers) == 0 {
		return fmt.Errorf("entity attachment member %q has no image parent", member.MemberID)
	}
	if src.editorialAttachments == nil {
		src.editorialAttachments = make(map[string][]editorialAttachmentWire)
	}
	if _, duplicate := src.editorialAttachments[member.MemberID]; duplicate {
		return fmt.Errorf("entity %q has more than one attachment composition", member.MemberID)
	}
	seen := make(map[string]struct{}, len(member.Attachments))
	admitted := append([]editorialAttachmentWire(nil), member.Attachments...)
	for index, attachment := range member.Attachments {
		id := strings.TrimSpace(attachment.AttachmentID)
		if id == "" {
			id = fmt.Sprintf("%s_attachment_%d", member.MemberID, index+1)
		}
		if _, duplicate := seen[id]; duplicate || strings.TrimSpace(attachment.Value) == "" {
			return fmt.Errorf("attachment %q is duplicated or has no value", id)
		}
		seen[id] = struct{}{}
		switch attachment.Role {
		case "date":
		case "metric":
			if strings.TrimSpace(attachment.Unit) == "" {
				return fmt.Errorf("metric attachment %q requires a unit", id)
			}
		case "caption":
			return fmt.Errorf("attachment %q role caption is not supported by the final text lowering", id)
		default:
			return fmt.Errorf("attachment %q has unsupported role %q", id, attachment.Role)
		}
		if attachment.Position != "" && attachment.Position != "auto" && attachment.Position != "above" &&
			attachment.Position != "below" && attachment.Position != "left" && attachment.Position != "right" && attachment.Position != "badge" {
			return fmt.Errorf("attachment %q has unsupported position %q", id, attachment.Position)
		}
		if attachment.MotionID != "" && !motionAdmitsTarget(attachment.MotionID, attachment.Role) {
			return fmt.Errorf("attachment %q motion %q does not admit target %q", id, attachment.MotionID, attachment.Role)
		}
		startUS, durationUS := member.StartUS, member.DurationUS
		if attachment.StartUS != 0 || attachment.DurationUS != 0 {
			startUS, durationUS = attachment.StartUS, attachment.DurationUS
			if startUS < 0 || durationUS <= 0 || startUS > maxInt64()-durationUS {
				return fmt.Errorf("attachment %q window needs start_us >= 0 and duration_us > 0", id)
			}
			if startUS < parentStartUS || startUS+durationUS > parentEndUS {
				return fmt.Errorf("attachment %q timing escapes its parent image timing", id)
			}
		}
		admitted[index].StartUS = startUS
		admitted[index].DurationUS = durationUS
	}
	src.editorialAttachments[member.MemberID] = admitted
	return nil
}

func validateEditorialSummary(composition editorialCompositionWire) error {
	if err := validateEditorialEnvelope(composition); err != nil {
		return err
	}
	if len(composition.Background) > 0 || len(composition.Chapter) > 0 {
		return fmt.Errorf("a summary composition may not carry a background or chapter")
	}
	if len(composition.Members) != 1 {
		return fmt.Errorf("requires exactly one member")
	}
	member := composition.Members[0]
	if member.Kind != "summary" || member.Reveal != "progressive" || strings.TrimSpace(member.MemberID) == "" ||
		member.DurationUS <= 0 || len(member.Points) < 2 || len(member.Points) > 3 {
		return fmt.Errorf("currently accepts one progressive summary member with 2..3 points")
	}
	if member.StartUS < 0 || member.DurationUS <= 0 || member.StartUS > maxInt64()-member.DurationUS {
		return fmt.Errorf("summary member has invalid timing")
	}
	windowEnd := composition.Window.StartUS + composition.Window.DurationUS
	memberEnd := member.StartUS + member.DurationUS
	if member.StartUS < composition.Window.StartUS || memberEnd > windowEnd || member.StartUS < 0 {
		return fmt.Errorf("summary member lies outside its scene window")
	}
	previousStart := int64(-1)
	previousEnd := int64(-1)
	for index, point := range member.Points {
		if point.StartUS < 0 || point.DurationUS <= 0 || point.StartUS > maxInt64()-point.DurationUS {
			return fmt.Errorf("summary point %d has invalid timing", index)
		}
		end := point.StartUS + point.DurationUS
		if strings.TrimSpace(point.Text) == "" || point.DurationUS <= 0 || point.StartUS < member.StartUS || end > memberEnd ||
			(index > 0 && (point.StartUS <= previousStart || point.StartUS < previousEnd)) {
			return fmt.Errorf("summary point %d has empty text, invalid timing, or is not strictly ordered", index)
		}
		previousStart, previousEnd = point.StartUS, end
	}
	if member.StartUS != member.Points[0].StartUS || memberEnd != previousEnd {
		return fmt.Errorf("summary member window must exactly cover its first and last source points")
	}
	return nil
}

// The geometry of a GENERATED summary is owned here, and only here. The
// composition wire carries text and timing, not layout: the planner says what
// the summary is, and this lowering decides the safe-area rows the semantic
// compiler then renders. These ratios are that decision, named so the rule is
// readable and a template change does not have to rediscover the numbers.
const (
	editorialSummaryVerticalMarginRatio = 0.08
	editorialSummaryRowFillRatio        = 0.8
	editorialSummaryWidthRatio          = 0.9
	editorialSummaryFontOfRowRatio      = 0.22
	editorialSummaryMaxFontPX           = 48
	editorialSummaryMinFontPX           = 18
)

func lowerEditorialSummary(src *semanticPlan, composition editorialCompositionWire) (string, []string, []semanticItem, int64, int64, error) {
	member := composition.Members[0]
	memberIDs := make([]string, len(member.Points))
	items := make([]semanticItem, len(member.Points))
	groupID := editorialStableID("edg", src.PlanID, composition.CompositionID)
	startMS := floorMicrosecondsToMilliseconds(member.Points[0].StartUS)
	last := member.Points[len(member.Points)-1]
	endMS := ceilMicrosecondsToMilliseconds(last.StartUS + last.DurationUS)
	if startMS < 0 || endMS <= startMS {
		return "", nil, nil, 0, 0, fmt.Errorf("summary timing is outside the millisecond timeline")
	}
	for index, point := range member.Points {
		pointStartMS := floorMicrosecondsToMilliseconds(point.StartUS)
		pointEndMS := ceilMicrosecondsToMilliseconds(point.StartUS + point.DurationUS)
		if pointEndMS <= pointStartMS || pointStartMS < startMS || pointEndMS > endMS {
			return "", nil, nil, 0, 0, fmt.Errorf("summary point %d cannot be represented on the millisecond timeline", index)
		}
		itemID := fmt.Sprintf("%s_p%d", editorialStableID("eds", src.PlanID, composition.CompositionID, member.MemberID), index+1)
		memberIDs[index] = itemID
		margin := float64(src.Height) * editorialSummaryVerticalMarginRatio
		rowHeight := (float64(src.Height) - 2*margin) / float64(len(member.Points))
		fontSize := rowHeight * editorialSummaryFontOfRowRatio
		if fontSize > editorialSummaryMaxFontPX {
			fontSize = editorialSummaryMaxFontPX
		}
		if fontSize < editorialSummaryMinFontPX {
			fontSize = editorialSummaryMinFontPX
		}
		items[index] = semanticItem{
			ID: itemID, SceneID: composition.SceneID,
			Kind: string(KindImportantPhrase), Template: "IMPORTANT_PHRASE", PresetID: PhraseDefaultPresetID,
			Text: point.Text, StartMS: pointStartMS, EndMS: pointEndMS,
			Params: map[string]any{
				"position_x":   float64(src.Width) / 2,
				"position_y":   margin + rowHeight*(float64(index)+0.5),
				"width":        float64(src.Width) * editorialSummaryWidthRatio,
				"height":       rowHeight * editorialSummaryRowFillRatio,
				"font_size_px": fontSize,
				"glow_size":    float64(0),
			},
		}
	}
	return groupID, memberIDs, items, startMS, endMS, nil
}

func editorialStableID(prefix string, parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return prefix + "_" + hex.EncodeToString(hash.Sum(nil)[:8])
}

func floorMicrosecondsToMilliseconds(value int64) int64 { return value / 1000 }

func ceilMicrosecondsToMilliseconds(value int64) int64 {
	if value <= 0 {
		return value / 1000
	}
	quotient := value / 1000
	if value%1000 != 0 {
		return quotient + 1
	}
	return quotient
}

func int64Pointer(value int64) *int64 { return &value }

func maxInt64() int64 { return int64(^uint64(0) >> 1) }
