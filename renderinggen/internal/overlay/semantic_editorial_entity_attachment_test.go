package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

// These tests characterize attachEditorialEntityData BEFORE it is decomposed.
// The contract they pin is the one the render depends on: which composition is
// admitted, which one is rejected, and the exact message of every rejection.
// The decomposition that follows is only allowed to change the shape of the
// code, never a single byte of these outcomes.

func entityAttachmentPlan() *semanticPlan {
	startUS, durationUS := int64(0), int64(2_000_000)
	return &semanticPlan{
		PlanID: "entity-attachment-plan", VideoID: "entity-attachment-video",
		Width: 1280, Height: 720, FPSNum: 24, FPSDen: 1,
		Items: []semanticItem{{
			ID: "photo", SceneID: "scene-1", EntityID: "entity:test",
			Kind: string(KindImageSynonym), Template: "IMAGE_OVERLAY", PresetID: "image_focus_in",
			MotionID: "image_focus_reveal", Text: "Test",
			StartUS: &startUS, DurationUS: &durationUS, StartMS: 0, EndMS: 2000,
			Assets: []SemanticAssetRef{{ID: "photo-asset", SHA256: strings.Repeat("b", 64), URL: "assets/photo.jpg", MediaType: "image/jpeg"}},
			Params: map[string]any{"width": 360, "height": 260},
		}},
	}
}

func entityAttachmentComposition() editorialCompositionWire {
	return editorialCompositionWire{
		SchemaVersion: editorialCompositionSchemaV1,
		CompositionID: "entity-attachment", SceneID: "scene-1",
		Window: editoriallayers.Window{StartUS: 0, DurationUS: 2_000_000},
		Members: []editorialCompositionMember{{
			MemberID: "photo", Kind: "entity", EntityID: "entity:test",
			StartUS: 0, DurationUS: 2_000_000,
			Attachments: []editorialAttachmentWire{
				{AttachmentID: "date", Role: "date", Value: "2024", Position: "auto"},
				{AttachmentID: "metric", Role: "metric", Value: "70", Unit: "million", Position: "badge", StartUS: 500_000, DurationUS: 1_000_000},
			},
		}},
	}
}

func entityAttachmentMember(composition *editorialCompositionWire) *editorialCompositionMember {
	return &composition.Members[0]
}

func entityAttachmentParent(plan *semanticPlan) *semanticItem {
	return &plan.Items[0]
}

// editorialAdmissionCase is one characterization row: mutate the fixture, then
// assert the exact rejection message, or that the composition was admitted.
type editorialAdmissionCase struct {
	name    string
	mutate  func(plan *semanticPlan, composition *editorialCompositionWire)
	wantErr string
}

// runEditorialAdmissionCases drives the characterization rows shared by the
// entity-attachment and map-callout admission tests: the exact message on a
// rejection, and no partial compiler state left behind (stored reports how many
// admission sets the plan holds).
func runEditorialAdmissionCases(t *testing.T, cases []editorialAdmissionCase, newPlan func() *semanticPlan, newComposition func() editorialCompositionWire, attach func(*semanticPlan, editorialCompositionWire) error, stored func(*semanticPlan) int) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, composition := newPlan(), newComposition()
			tc.mutate(plan, &composition)
			seeded := stored(plan)
			err := attach(plan, composition)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("attach editorial composition: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error %q, got %d admitted sets", tc.wantErr, stored(plan))
			}
			if err.Error() != tc.wantErr {
				t.Fatalf("error = %q, want %q", err.Error(), tc.wantErr)
			}
			// A rejected composition must not leave partial compiler state.
			if got := stored(plan); got != seeded {
				t.Fatalf("rejected composition stored %d admission sets, want the seeded %d", got, seeded)
			}
		})
	}
}

func TestEditorialEntityAttachmentIsCharacterized(t *testing.T) {
	cases := []editorialAdmissionCase{
		{
			name:   "valid date and metric are admitted",
			mutate: func(*semanticPlan, *editorialCompositionWire) {},
		},
		{
			name: "invalid envelope",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				composition.SchemaVersion = "editorial_composition.v2"
			},
			wantErr: `entity attachment composition requires schema_version "editorial_composition.v1", composition_id, scene_id, and a positive non-overflowing window`,
		},
		{
			name: "background is not preserved",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				composition.Background = json.RawMessage(`{"kind":"color"}`)
			},
			wantErr: "entity attachment composition includes a background, chapter, link, persistence, or z-order that this lowering cannot preserve",
		},
		{
			name: "persistent member is not preserved",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Persistent = true
			},
			wantErr: "entity attachment composition includes a background, chapter, link, persistence, or z-order that this lowering cannot preserve",
		},
		{
			name: "member without attachments",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments = nil
			},
			wantErr: "entity attachment member requires identity, bounded timing, and at least one attachment",
		},
		{
			name: "member without entity identity",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).EntityID = "  "
			},
			wantErr: "entity attachment member requires identity, bounded timing, and at least one attachment",
		},
		{
			name: "member outside the composition window",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).DurationUS = 3_000_000
			},
			wantErr: "entity attachment member requires identity, bounded timing, and at least one attachment",
		},
		{
			name: "unknown parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).MemberID = "absent"
			},
			wantErr: `entity attachment member "absent" does not identify an existing semantic image item`,
		},
		{
			name: "parent belongs to another scene",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				entityAttachmentParent(plan).SceneID = "scene-2"
			},
			wantErr: `entity attachment member "photo" belongs to scene "scene-2", not "scene-1"`,
		},
		{
			name: "parent identity does not match",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				entityAttachmentParent(plan).EntityID = "entity:other"
			},
			wantErr: `entity attachment member "photo" does not match its parent's verified entity identity`,
		},
		{
			name: "parent identity is unresolved",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				entityAttachmentParent(plan).EntityID = ""
			},
			wantErr: `entity attachment member "photo" does not match its parent's verified entity identity`,
		},
		{
			name: "parent identity resolves through entity_ref",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				parent := entityAttachmentParent(plan)
				parent.EntityID = ""
				parent.EntityRef = &semanticEntityRef{CanonicalEntityID: "entity:test"}
			},
		},
		{
			name: "member motion differs from the parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).MotionID = "image_whip"
			},
			wantErr: `entity attachment member "photo" motion differs from the active parent item`,
		},
		{
			name: "member label differs from the parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Label = "Other"
			},
			wantErr: `entity attachment member "photo" label differs from the active parent item`,
		},
		{
			name: "member asset is not declared by the parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Asset = &editorialAssetWire{AssetID: "other-asset", SHA256: strings.Repeat("b", 64), MediaType: "image/jpeg"}
			},
			wantErr: `entity attachment member "photo" asset does not match the verified parent image`,
		},
		{
			name: "member asset digest differs from the parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Asset = &editorialAssetWire{AssetID: "photo-asset", SHA256: strings.Repeat("c", 64), MediaType: "image/jpeg"}
			},
			wantErr: `entity attachment member "photo" asset does not match the verified parent image`,
		},
		{
			name: "member timing escapes the parent image",
			mutate: func(plan *semanticPlan, composition *editorialCompositionWire) {
				// The member still fits the composition window; only the parent
				// image is shorter, so this is the containment gate.
				shorter := int64(1_000_000)
				parent := entityAttachmentParent(plan)
				parent.DurationUS = &shorter
				parent.EndMS = 1000
				member := entityAttachmentMember(composition)
				member.StartUS, member.DurationUS = 500_000, 1_000_000
			},
			wantErr: `entity attachment member "photo" escapes its parent image timing`,
		},
		{
			name: "text-only entity card is a valid parent",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				parent := entityAttachmentParent(plan)
				parent.Assets = nil
				parent.Text = "2025 Donald Trump"
			},
		},
		{
			name: "parent has neither image nor text",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				parent := entityAttachmentParent(plan)
				parent.Assets = nil
				parent.Text = ""
			},
			wantErr: `entity attachment member "photo" has no image or text parent`,
		},
		{
			name: "second composition for the same entity",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				plan.editorialAttachments = map[string][]editorialAttachmentWire{"photo": nil}
			},
			wantErr: `entity "photo" has more than one attachment composition`,
		},
		{
			name: "duplicate attachment id",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				member := entityAttachmentMember(composition)
				member.Attachments = []editorialAttachmentWire{
					{AttachmentID: "date", Role: "date", Value: "2024"},
					{AttachmentID: "date", Role: "date", Value: "2025"},
				}
			},
			wantErr: `attachment "date" is duplicated or has no value`,
		},
		{
			name: "attachment without a value",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[0].Value = "  "
			},
			wantErr: `attachment "date" is duplicated or has no value`,
		},
		{
			name: "metric without a unit",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[1].Unit = ""
			},
			wantErr: `metric attachment "metric" requires a unit`,
		},
		{
			name: "caption role is not lowered",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[0].Role = "caption"
			},
			wantErr: `attachment "date" role caption is not supported by the final text lowering`,
		},
		{
			name: "unknown role",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[0].Role = "source"
			},
			wantErr: `attachment "date" has unsupported role "source"`,
		},
		{
			name: "unsupported position",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[0].Position = "middle"
			},
			wantErr: `attachment "date" has unsupported position "middle"`,
		},
		{
			name: "motion does not admit the attachment role",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				entityAttachmentMember(composition).Attachments[0].MotionID = "metric_counter_rise"
			},
			wantErr: `attachment "date" motion "metric_counter_rise" does not admit target "date"`,
		},
		{
			name: "attachment window is half specified",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				attachment := &entityAttachmentMember(composition).Attachments[0]
				attachment.StartUS, attachment.DurationUS = 500_000, 0
			},
			wantErr: `attachment "date" window needs start_us >= 0 and duration_us > 0`,
		},
		{
			name: "attachment window escapes the parent image",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				attachment := &entityAttachmentMember(composition).Attachments[0]
				attachment.StartUS, attachment.DurationUS = 1_500_000, 1_000_000
			},
			wantErr: `attachment "date" timing escapes its parent image timing`,
		},
	}

	runEditorialAdmissionCases(t, cases, entityAttachmentPlan, entityAttachmentComposition, attachEditorialEntityData,
		func(plan *semanticPlan) int { return len(plan.editorialAttachments) })
}

func TestEditorialEntityAttachmentAdmittedStateIsGolden(t *testing.T) {
	plan := entityAttachmentPlan()
	composition := entityAttachmentComposition()
	if err := attachEditorialEntityData(plan, composition); err != nil {
		t.Fatalf("attach editorial entity data: %v", err)
	}
	admitted, err := json.MarshalIndent(plan.editorialAttachments, "", "  ")
	if err != nil {
		t.Fatalf("marshal admitted attachments: %v", err)
	}
	admitted = append(admitted, '\n')
	goldenPath := filepath.Join("testdata", "editorial_entity_attachment_admitted.json")
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s: %v\nactual:\n%s", goldenPath, err, admitted)
	}
	if string(want) != string(admitted) {
		t.Fatalf("admitted attachment state drifted from %s\n--- want ---\n%s\n--- got ---\n%s", goldenPath, want, admitted)
	}
}
