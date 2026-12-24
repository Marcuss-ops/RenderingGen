package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

// These tests characterize attachEditorialMapCallouts BEFORE it is decomposed.
// They pin the contract the render depends on: which callout composition is
// admitted, its admitted box/window/placement, and the exact message of every
// rejection. The decomposition may reshape the code, never these outcomes.

func mapCalloutPlan() *semanticPlan {
	startUS, durationUS := int64(0), int64(3_000_000)
	return &semanticPlan{
		PlanID: "map-callout-plan", VideoID: "map-callout-video",
		Width: 1280, Height: 720, FPSNum: 24, FPSDen: 1,
		Items: []semanticItem{{
			ID: "map", SceneID: "scene-1", Kind: string(KindMap),
			StartUS: &startUS, DurationUS: &durationUS, StartMS: 0, EndMS: 3000,
			Assets: []SemanticAssetRef{
				{ID: "pin-photo", SHA256: strings.Repeat("d", 64), URL: "assets/maps/pin-photo.jpg", MediaType: "image/jpeg"},
				{ID: "pin-video", SHA256: strings.Repeat("e", 64), URL: "assets/maps/pin-video.mp4", MediaType: "video/mp4"},
			},
			Map: &SemanticMap{Pins: []SemanticMapPin{
				{ID: "target", Label: "Target", Latitude: 0, Longitude: 0},
				{ID: "second", Label: "Second", Latitude: 1, Longitude: 1},
			}},
		}},
	}
}

func mapCalloutAsset() *editorialAssetWire {
	return &editorialAssetWire{AssetID: "pin-photo", SHA256: strings.Repeat("d", 64), MediaType: "image/jpeg"}
}

func mapCalloutWire(pinID string, latitude, longitude float64) editorialMapPinWire {
	return editorialMapPinWire{
		PinID: pinID, Latitude: latitude, Longitude: longitude,
		Callout: &editorialMapCalloutWire{
			Kind: "photo", Asset: mapCalloutAsset(),
			Connector: "leader_line", Placement: "auto", Choreography: "image_focus_reveal",
		},
	}
}

func mapCalloutComposition() editorialCompositionWire {
	return editorialCompositionWire{
		SchemaVersion: editorialCompositionSchemaV1,
		CompositionID: "map-callout", SceneID: "scene-1",
		Window: editoriallayers.Window{StartUS: 0, DurationUS: 3_000_000},
		Members: []editorialCompositionMember{{
			MemberID: "map", Kind: "map", StartUS: 0, DurationUS: 3_000_000,
			Pins: []editorialMapPinWire{mapCalloutWire("target", 0, 0)},
		}},
	}
}

func mapCalloutMember(composition *editorialCompositionWire) *editorialCompositionMember {
	return &composition.Members[0]
}

func mapCalloutParent(plan *semanticPlan) *semanticItem {
	return &plan.Items[0]
}

func mapCalloutPin(composition *editorialCompositionWire, index int) *editorialMapCalloutWire {
	return mapCalloutMember(composition).Pins[index].Callout
}

func TestEditorialMapCalloutAdmissionIsCharacterized(t *testing.T) {
	cases := []editorialAdmissionCase{
		{
			name:   "valid default callout is admitted",
			mutate: func(*semanticPlan, *editorialCompositionWire) {},
		},
		{
			name: "invalid envelope",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				composition.CompositionID = ""
			},
			wantErr: `map callout composition requires schema_version "editorial_composition.v1", composition_id, scene_id, and a positive non-overflowing window`,
		},
		{
			name: "background is not preserved",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				composition.Background = json.RawMessage(`{"kind":"color"}`)
			},
			wantErr: "map callout member requires bounded identity, no unsupported composition fields, and callout pins",
		},
		{
			name: "member without pins",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).Pins = nil
			},
			wantErr: "map callout member requires bounded identity, no unsupported composition fields, and callout pins",
		},
		{
			name: "member without identity",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).MemberID = " "
			},
			wantErr: "map callout member requires bounded identity, no unsupported composition fields, and callout pins",
		},
		{
			name: "member outside the composition window",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).DurationUS = 4_000_000
			},
			wantErr: "map callout member requires bounded identity, no unsupported composition fields, and callout pins",
		},
		{
			name: "unknown parent",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).MemberID = "absent"
			},
			wantErr: `map callout member "absent" does not identify an existing map item`,
		},
		{
			name: "parent is not a map",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				mapCalloutParent(plan).Map = nil
			},
			wantErr: `map callout member "map" does not identify an existing map item`,
		},
		{
			name: "parent has another kind",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				mapCalloutParent(plan).Kind = string(KindImageSynonym)
			},
			wantErr: `map callout member "map" does not identify an existing map item`,
		},
		{
			name: "parent belongs to another scene",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				mapCalloutParent(plan).SceneID = "scene-2"
			},
			wantErr: `map callout member "map" belongs to scene "scene-2", not "scene-1"`,
		},
		{
			name: "member timing escapes the map item",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				shorter := int64(1_000_000)
				parent := mapCalloutParent(plan)
				parent.DurationUS = &shorter
				parent.EndMS = 1000
			},
			wantErr: `map callout member "map" escapes its map item timing`,
		},
		{
			name: "callout references an undeclared pin",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).Pins = []editorialMapPinWire{mapCalloutWire("ghost", 0, 0)}
			},
			wantErr: `map callout references undeclared pin "ghost"`,
		},
		{
			name: "duplicate callouts for one pin",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).Pins = []editorialMapPinWire{
					mapCalloutWire("target", 0, 0),
					mapCalloutWire("target", 0, 0),
				}
			},
			wantErr: `map pin "target" has duplicate callouts`,
		},
		{
			name: "callout coordinates differ from the verified pin",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).Pins[0].Latitude = 5
			},
			wantErr: `map callout pin "target" coordinates differ from the verified map pin`,
		},
		{
			name: "pins without callouts are not an admission",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutMember(composition).Pins[0].Callout = nil
			},
			wantErr: "map callout composition has no callouts",
		},
		{
			name: "callout kind is not photo",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Kind = "video"
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "callout without an asset",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Asset = nil
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "callout asset is not content addressed",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Asset.SHA256 = "short"
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "unsupported connector",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Connector = "elbow"
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "unsupported placement",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Placement = "middle"
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "empty choreography",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Choreography = " "
			},
			wantErr: `map pin "target" has an incomplete or unsupported photo callout`,
		},
		{
			name: "choreography does not admit an image callout",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Choreography = "date_calendar_flip"
			},
			wantErr: `map pin "target" choreography "date_calendar_flip" does not admit an image callout`,
		},
		{
			name: "authored box is too small",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Width, mapCalloutPin(composition, 0).Height = 10, 10
			},
			wantErr: `map pin "target" callout box 10x10 is outside 64x48..half canvas`,
		},
		{
			name: "authored box is half specified",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Width = 300
			},
			wantErr: `map pin "target" callout box 300x0 is outside 64x48..half canvas`,
		},
		{
			name: "authored box exceeds half the canvas",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Width, mapCalloutPin(composition, 0).Height = 700, 180
			},
			wantErr: `map pin "target" callout box 700x180 is outside 64x48..half canvas`,
		},
		{
			name: "authored window is half specified",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).StartUS = 500_000
			},
			wantErr: `map pin "target" callout window needs start_us >= 0 and duration_us > 0`,
		},
		{
			name: "authored window escapes the map item",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				callout := mapCalloutPin(composition, 0)
				callout.StartUS, callout.DurationUS = 2_500_000, 1_000_000
			},
			wantErr: `map pin "target" callout timing escapes its map item window`,
		},
		{
			name: "asset digest differs from the map item ref",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Asset.SHA256 = strings.Repeat("f", 64)
			},
			wantErr: `map pin "target" callout asset does not match a verified map item asset_ref`,
		},
		{
			name: "declared asset is not an image",
			mutate: func(_ *semanticPlan, composition *editorialCompositionWire) {
				mapCalloutPin(composition, 0).Asset = &editorialAssetWire{AssetID: "pin-video", SHA256: strings.Repeat("e", 64), MediaType: "video/mp4"}
			},
			wantErr: `map pin "target" callout asset does not match a verified map item asset_ref`,
		},
		{
			name: "second composition for the same map",
			mutate: func(plan *semanticPlan, _ *editorialCompositionWire) {
				plan.editorialMapCallouts = map[string][]editorialMapCallout{"map": nil}
			},
			wantErr: `map "map" has more than one callout composition`,
		},
	}

	runEditorialAdmissionCases(t, cases, mapCalloutPlan, mapCalloutComposition, attachEditorialMapCallouts,
		func(plan *semanticPlan) int { return len(plan.editorialMapCallouts) })
}

func TestEditorialMapCalloutAdmittedStateIsGolden(t *testing.T) {
	composition := mapCalloutComposition()
	// The second pin authors everything the wire can author: box, window,
	// placement and the first-draft connector spelling.
	authored := mapCalloutWire("second", 1, 1)
	authored.Callout.Connector = "leader"
	authored.Callout.Placement = "left"
	authored.Callout.Width, authored.Callout.Height = 300, 180
	authored.Callout.StartUS, authored.Callout.DurationUS = 1_000_000, 1_000_000
	mapCalloutMember(&composition).Pins = append(mapCalloutMember(&composition).Pins, authored)

	plan := mapCalloutPlan()
	if err := attachEditorialMapCallouts(plan, composition); err != nil {
		t.Fatalf("attach editorial map callouts: %v", err)
	}
	admitted, err := json.MarshalIndent(plan.editorialMapCallouts, "", "  ")
	if err != nil {
		t.Fatalf("marshal admitted callouts: %v", err)
	}
	admitted = append(admitted, '\n')
	goldenPath := filepath.Join("testdata", "editorial_map_callout_admitted.json")
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s: %v\nactual:\n%s", goldenPath, err, admitted)
	}
	if string(want) != string(admitted) {
		t.Fatalf("admitted callout state drifted from %s\n--- want ---\n%s\n--- got ---\n%s", goldenPath, want, admitted)
	}
}
