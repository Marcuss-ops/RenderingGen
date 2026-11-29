package overlay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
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
}

type editorialMapCallout struct {
	PinID     string
	Asset     editorialAssetWire
	Placement string
	MotionID  string
	Width     float64
	Height    float64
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
	StartUS      int64  `json:"-"`
	DurationUS   int64  `json:"-"`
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

func attachEditorialMapCallouts(src *semanticPlan, composition editorialCompositionWire) error {
	if composition.SchemaVersion != editorialCompositionSchemaV1 || strings.TrimSpace(composition.CompositionID) == "" ||
		strings.TrimSpace(composition.SceneID) == "" || composition.Window.StartUS < 0 || composition.Window.DurationUS <= 0 ||
		composition.Window.StartUS > maxInt64()-composition.Window.DurationUS {
		return fmt.Errorf("map callout composition has an invalid schema, identity, or window")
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
	mapStartUS := item.StartMS * 1000
	if item.StartUS != nil {
		mapStartUS = *item.StartUS
	}
	mapDurationUS := (item.EndMS - item.StartMS) * 1000
	if item.DurationUS != nil {
		mapDurationUS = *item.DurationUS
	}
	if mapDurationUS <= 0 || member.StartUS < mapStartUS || member.StartUS+member.DurationUS > mapStartUS+mapDurationUS {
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
		if callout.Kind != "photo" || callout.Asset == nil || strings.TrimSpace(callout.Asset.AssetID) == "" || len(callout.Asset.SHA256) != 64 ||
			(callout.Connector != "" && callout.Connector != "leader") || (callout.Placement != "" && callout.Placement != "auto" && callout.Placement != "left" && callout.Placement != "right" && callout.Placement != "above" && callout.Placement != "below") || strings.TrimSpace(callout.Choreography) == "" {
			return fmt.Errorf("map pin %q has an incomplete or unsupported photo callout", pin.PinID)
		}
		if !motionAdmitsTarget(callout.Choreography, TargetImage) {
			return fmt.Errorf("map pin %q choreography %q does not admit an image callout", pin.PinID, callout.Choreography)
		}
		verified := false
		for _, ref := range item.Assets {
			if ref.ID == callout.Asset.AssetID && strings.EqualFold(ref.SHA256, callout.Asset.SHA256) && strings.HasPrefix(strings.ToLower(ref.MediaType), "image/") {
				verified = true
				break
			}
		}
		if !verified {
			return fmt.Errorf("map pin %q callout asset does not match a verified map item asset_ref", pin.PinID)
		}
		accepted = append(accepted, editorialMapCallout{PinID: pin.PinID, Asset: *callout.Asset, Placement: callout.Placement, MotionID: callout.Choreography, Width: 220, Height: 140})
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
	if composition.SchemaVersion != editorialCompositionSchemaV1 || strings.TrimSpace(composition.CompositionID) == "" ||
		strings.TrimSpace(composition.SceneID) == "" || composition.Window.StartUS < 0 || composition.Window.DurationUS <= 0 ||
		composition.Window.StartUS > maxInt64()-composition.Window.DurationUS {
		return fmt.Errorf("entity attachment composition has an invalid schema, identity, or window")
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
	if parentEntityID == "" || parentEntityID != member.EntityID {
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
	parentStartUS := parent.StartMS * 1000
	if parent.StartUS != nil {
		parentStartUS = *parent.StartUS
	}
	parentDurationUS := (parent.EndMS - parent.StartMS) * 1000
	if parent.DurationUS != nil {
		parentDurationUS = *parent.DurationUS
	}
	if parentDurationUS <= 0 || member.StartUS < parentStartUS || member.StartUS+member.DurationUS > parentStartUS+parentDurationUS {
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
	}
	admitted := append([]editorialAttachmentWire(nil), member.Attachments...)
	for index := range admitted {
		admitted[index].StartUS = member.StartUS
		admitted[index].DurationUS = member.DurationUS
	}
	src.editorialAttachments[member.MemberID] = admitted
	return nil
}

func validateEditorialSummary(composition editorialCompositionWire) error {
	if composition.SchemaVersion != editorialCompositionSchemaV1 ||
		strings.TrimSpace(composition.CompositionID) == "" || strings.TrimSpace(composition.SceneID) == "" ||
		len(composition.Background) > 0 || len(composition.Chapter) > 0 {
		return fmt.Errorf("requires schema_version %q, composition_id, and scene_id", editorialCompositionSchemaV1)
	}
	if composition.Window.StartUS < 0 || composition.Window.DurationUS <= 0 ||
		composition.Window.StartUS > maxInt64()-composition.Window.DurationUS || len(composition.Members) != 1 {
		return fmt.Errorf("requires one member inside a positive composition window")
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
		margin := float64(src.Height) * 0.08
		rowHeight := (float64(src.Height) - 2*margin) / float64(len(member.Points))
		fontSize := rowHeight * 0.22
		if fontSize > 48 {
			fontSize = 48
		}
		if fontSize < 18 {
			fontSize = 18
		}
		items[index] = semanticItem{
			ID: itemID, SceneID: composition.SceneID,
			Kind: string(KindImportantPhrase), Template: "IMPORTANT_PHRASE", PresetID: PhraseDefaultPresetID,
			Text: point.Text, StartMS: pointStartMS, EndMS: pointEndMS,
			Params: map[string]any{
				"position_x":   float64(src.Width) / 2,
				"position_y":   margin + rowHeight*(float64(index)+0.5),
				"width":        float64(src.Width) * 0.9,
				"height":       rowHeight * 0.8,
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
