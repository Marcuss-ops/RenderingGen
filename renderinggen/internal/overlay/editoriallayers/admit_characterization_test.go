package editoriallayers

import (
	"errors"
	"strings"
	"testing"
)

// TestAdmitCharacterization pins the observable admission contract: for every
// rejection rule, the FIRST error the caller sees (code, layer and detail) must
// stay identical across a refactor. It was written before (*Document).Admit was
// split into named stages and is the guard for that split.
func TestAdmitCharacterization(t *testing.T) {
	imageAsset := func() *AssetRef {
		return &AssetRef{AssetID: "asset-1", SHA256: strings.Repeat("a", 64), MediaType: "image/png"}
	}
	layer := func(id, role string) Layer {
		return Layer{LayerID: id, Role: role, DurationUS: 1_000_000}
	}
	document := func(layers ...Layer) *Document {
		return &Document{
			CompositionID: "comp-1",
			SceneID:       "scene-1",
			Window:        Window{StartUS: 0, DurationUS: 10_000_000},
			Layers:        layers,
		}
	}
	background := func(id string, z int) Layer {
		l := layer(id, RoleBackground)
		l.Z = z
		return l
	}

	tests := []struct {
		name         string
		doc          *Document
		wantCode     string
		wantLayer    string
		wantDetail   string
		detailPrefix bool
	}{
		{
			name:       "nil document",
			doc:        nil,
			wantCode:   CodeMissingField,
			wantDetail: "document",
		},
		{
			name: "missing composition id",
			doc: func() *Document {
				d := document()
				d.CompositionID = " "
				return d
			}(),
			wantCode:   CodeMissingField,
			wantDetail: "composition_id",
		},
		{
			name: "missing scene id",
			doc: func() *Document {
				d := document()
				d.SceneID = ""
				return d
			}(),
			wantCode:   CodeMissingField,
			wantDetail: "scene_id",
		},
		{
			name: "invalid window",
			doc: func() *Document {
				d := document()
				d.Window = Window{StartUS: -1, DurationUS: 0}
				return d
			}(),
			wantCode:   CodeInvalidWindow,
			wantDetail: "start=-1 duration=0",
		},
		{
			name:       "empty layer id",
			doc:        document(Layer{Role: RoleImage, DurationUS: 1}),
			wantCode:   CodeMissingField,
			wantDetail: "layers[0].layer_id",
		},
		{
			name:      "duplicate layer id",
			doc:       document(layer("dup", RoleImage), layer("dup", RoleImage)),
			wantCode:  CodeDuplicateLayer,
			wantLayer: "dup",
		},
		{
			name:       "unknown role",
			doc:        document(Layer{LayerID: "a", Role: "not_a_role", DurationUS: 1_000_000}),
			wantCode:   CodeUnknownRole,
			wantLayer:  "a",
			wantDetail: "not_a_role",
		},
		{
			name:       "non-positive duration",
			doc:        document(Layer{LayerID: "a", Role: RoleImage, DurationUS: 0}),
			wantCode:   CodeInvalidWindow,
			wantLayer:  "a",
			wantDetail: "duration=0",
		},
		{
			name: "layer outside window",
			doc: func() *Document {
				l := layer("a", RoleImage)
				l.StartUS = 9_500_000
				l.DurationUS = 1_000_000
				return document(l)
			}(),
			wantCode:  CodeOutsideWindow,
			wantLayer: "a",
		},
		{
			name: "layers out of order",
			doc: func() *Document {
				first := layer("first", RoleImage)
				first.StartUS = 2_000_000
				second := layer("second", RoleImage)
				second.StartUS = 1_000_000
				return document(first, second)
			}(),
			wantCode:   CodeUnordered,
			wantLayer:  "second",
			wantDetail: "layers must be ordered by (start_us, z, layer_id)",
		},
		{
			name:      "two backgrounds",
			doc:       document(background("bg1", ZBackground), background("bg2", ZBackground)),
			wantCode:  CodeBackgroundConflict,
			wantLayer: "bg2",
		},
		{
			name:       "background z is not reserved",
			doc:        document(background("bg", 0)),
			wantCode:   CodeBackgroundZ,
			wantLayer:  "bg",
			wantDetail: "z=0",
		},
		{
			name: "background asset is not content addressed",
			doc: func() *Document {
				l := background("bg", ZBackground)
				l.Asset = &AssetRef{AssetID: "asset-1", SHA256: "short"}
				return document(l)
			}(),
			wantCode:   CodeCalloutAssetUnverified,
			wantLayer:  "bg",
			wantDetail: "background asset",
		},
		{
			name:       "chart payload missing",
			doc:        document(layer("chart", RoleChart)),
			wantCode:   CodePayloadMissing,
			wantLayer:  "chart",
			wantDetail: "chart",
		},
		{
			name: "map pin payload is malformed",
			doc: func() *Document {
				l := layer("map", RoleMap)
				l.Map = []byte(`{"pins":"not-an-array"}`)
				return document(l)
			}(),
			wantCode:     CodePayloadMissing,
			wantLayer:    "map",
			wantDetail:   "invalid map pin payload: ",
			detailPrefix: true,
		},
		{
			name: "map link group is forbidden",
			doc: func() *Document {
				l := layer("map", RoleMap)
				l.Map = []byte(`{"pins":[]}`)
				l.LinkGroup = "chain-1"
				return document(l)
			}(),
			wantCode:   CodeMapChainForbidden,
			wantLayer:  "map",
			wantDetail: "chain-1",
		},
		{
			name: "callout without anchor",
			doc: func() *Document {
				l := layer("callout", RoleMapCallout)
				l.Asset = imageAsset()
				l.MotionID = "move"
				l.Position = "auto"
				return document(l)
			}(),
			wantCode:  CodeCalloutUnanchored,
			wantLayer: "callout",
		},
		{
			name: "callout asset is unverified",
			doc: func() *Document {
				l := layer("callout", RoleMapCallout)
				l.AnchorPinID = "p1"
				l.MotionID = "move"
				l.Position = "auto"
				return document(l)
			}(),
			wantCode:  CodeCalloutAssetUnverified,
			wantLayer: "callout",
		},
		{
			name: "callout choreography missing",
			doc: func() *Document {
				l := layer("callout", RoleMapCallout)
				l.AnchorPinID = "p1"
				l.Asset = imageAsset()
				l.Position = "auto"
				return document(l)
			}(),
			wantCode:   CodeCalloutMotionMissing,
			wantLayer:  "callout",
			wantDetail: "a declared callout choreography is required",
		},
		{
			name: "callout placement unknown",
			doc: func() *Document {
				l := layer("callout", RoleMapCallout)
				l.AnchorPinID = "p1"
				l.Asset = imageAsset()
				l.MotionID = "move"
				l.Position = "middle"
				return document(l)
			}(),
			wantCode:   CodeCalloutPlacement,
			wantLayer:  "callout",
			wantDetail: "middle",
		},
		{
			name: "callout without a map layer",
			doc: func() *Document {
				l := layer("callout", RoleMapCallout)
				l.AnchorPinID = "p1"
				l.Asset = imageAsset()
				l.MotionID = "move"
				l.Position = "auto"
				return document(l)
			}(),
			wantCode:   CodeCalloutUnanchored,
			wantLayer:  "callout",
			wantDetail: "callout without a map layer",
		},
		{
			name: "callout on an unknown pin",
			doc: func() *Document {
				m := layer("map", RoleMap)
				m.Map = []byte(`{"pins":[{"id":"p1"}]}`)
				c := layer("callout", RoleMapCallout)
				c.AnchorPinID = "p2"
				c.Asset = imageAsset()
				c.MotionID = "move"
				c.Position = "auto"
				return document(m, c)
			}(),
			wantCode:   CodeCalloutUnanchored,
			wantLayer:  "callout",
			wantDetail: "unknown pin p2",
		},
		{
			name: "duplicate callout on one pin",
			doc: func() *Document {
				m := layer("map", RoleMap)
				m.Map = []byte(`{"pins":[{"id":"p1"}]}`)
				first := layer("callout-1", RoleMapCallout)
				first.AnchorPinID = "p1"
				first.Asset = imageAsset()
				first.MotionID = "move"
				first.Position = "auto"
				second := first
				second.LayerID = "callout-2"
				return document(m, first, second)
			}(),
			wantCode:   CodeCalloutDuplicate,
			wantLayer:  "callout-2",
			wantDetail: "p1",
		},
		{
			name:       "chapter payload missing",
			doc:        document(layer("chapter", RoleChapter)),
			wantCode:   CodePayloadMissing,
			wantLayer:  "chapter",
			wantDetail: "chapter",
		},
		{
			name: "chapter does not open the composition",
			doc: func() *Document {
				l := layer("chapter", RoleChapter)
				l.StartUS = 1_000_000
				l.Chapter = []byte(`{}`)
				return document(l)
			}(),
			wantCode:   CodeChapterWindow,
			wantLayer:  "chapter",
			wantDetail: "a chapter opens its composition",
		},
		{
			name:       "attachment without a parent",
			doc:        document(layer("metric", RoleMetric)),
			wantCode:   CodeOrphanAttachment,
			wantLayer:  "metric",
			wantDetail: "attachment without parent",
		},
		{
			name: "attachment placement unknown",
			doc: func() *Document {
				l := layer("metric", RoleMetric)
				l.ParentLayerID = "img"
				l.Position = "middle"
				return document(l)
			}(),
			wantCode:   CodeAttachmentPlacement,
			wantLayer:  "metric",
			wantDetail: "middle",
		},
		{
			name: "attachment parent appears later",
			doc: func() *Document {
				metric := layer("metric", RoleMetric)
				metric.ParentLayerID = "img"
				img := layer("img", RoleImage)
				img.StartUS = 1_000_000
				return document(metric, img)
			}(),
			wantCode:   CodeOrphanAttachment,
			wantLayer:  "metric",
			wantDetail: "img",
		},
		{
			name: "standalone and attached date conflict",
			doc: func() *Document {
				img := layer("img", RoleImage)
				standalone := layer("date-standalone", RoleDate)
				attached := layer("date-attached", RoleDate)
				attached.ParentLayerID = "img"
				return document(img, standalone, attached)
			}(),
			wantCode:  CodeDuplicateDate,
			wantLayer: "date-standalone",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := tc.doc.Admit()
			if err == nil {
				t.Fatalf("Admit accepted an invalid document: plan=%+v", plan)
			}
			var admissionErr *Error
			if !errors.As(err, &admissionErr) {
				t.Fatalf("error = %T %v, want *Error", err, err)
			}
			if admissionErr.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q (error: %v)", admissionErr.Code, tc.wantCode, err)
			}
			if admissionErr.LayerID != tc.wantLayer {
				t.Fatalf("layer = %q, want %q (error: %v)", admissionErr.LayerID, tc.wantLayer, err)
			}
			if tc.detailPrefix {
				if !strings.HasPrefix(admissionErr.Detail, tc.wantDetail) {
					t.Fatalf("detail = %q, want prefix %q", admissionErr.Detail, tc.wantDetail)
				}
			} else if admissionErr.Detail != tc.wantDetail {
				t.Fatalf("detail = %q, want %q", admissionErr.Detail, tc.wantDetail)
			}
		})
	}
}

// TestAdmitCharacterizationAcceptedPlan pins the other half of the contract:
// the accepted document still produces the same role counts, attachment and
// callout indexes after the staged split.
func TestAdmitCharacterizationAcceptedPlan(t *testing.T) {
	asset := &AssetRef{AssetID: "asset-1", SHA256: strings.Repeat("b", 64), MediaType: "image/png"}
	doc := &Document{
		CompositionID: "comp-1",
		SceneID:       "scene-1",
		Window:        Window{StartUS: 0, DurationUS: 10_000_000},
		Layers: []Layer{
			{LayerID: "bg", Role: RoleBackground, Z: ZBackground, DurationUS: 10_000_000},
			{LayerID: "map", Role: RoleMap, DurationUS: 5_000_000, Map: []byte(`{"pins":[{"id":"p1"}]}`)},
			{LayerID: "callout", Role: RoleMapCallout, DurationUS: 2_000_000, AnchorPinID: "p1", Asset: asset, MotionID: "move", Position: "auto"},
			{LayerID: "img", Role: RoleImage, DurationUS: 4_000_000},
			{LayerID: "date", Role: RoleDate, DurationUS: 1_000_000, ParentLayerID: "img", Position: "below"},
		},
	}
	plan, err := doc.Admit()
	if err != nil {
		t.Fatalf("Admit rejected a valid document: %v", err)
	}
	wantCounts := map[string]int{RoleBackground: 1, RoleMap: 1, RoleMapCallout: 1, RoleImage: 1, RoleDate: 1}
	for role, want := range wantCounts {
		if got := plan.RoleCounts[role]; got != want {
			t.Errorf("RoleCounts[%q] = %d, want %d", role, got, want)
		}
	}
	if got := plan.Callouts["p1"]; got != "callout" {
		t.Errorf("Callouts[p1] = %q, want callout", got)
	}
	if got := plan.Attachments["img"]; len(got) != 1 || got[0] != "date" {
		t.Errorf("Attachments[img] = %v, want [date]", got)
	}
}
