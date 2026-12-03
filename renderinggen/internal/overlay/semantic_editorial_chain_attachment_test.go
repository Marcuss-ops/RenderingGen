package overlay

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// chainEntityAttachmentPlan is two entity cards fused into one image_chain with
// the planner-folded date admitted on one segment. The composition addresses
// the segment with the renderer identity the chain compiler assigns it.
func chainEntityAttachmentPlan(chainCamera, memberID string, memberStartUS, memberDurationUS int64, entityID string) map[string]any {
	chain := func(segmentID string, startUS, durationUS int64) map[string]any {
		return map[string]any{
			"text": "", "motion_id": "image_focus_reveal", "preset_id": "image_scale_in",
			"template_id": "IMAGE_OVERLAY", "kind": "image", "entity_id": segmentID,
			"start_us": startUS, "duration_us": durationUS,
			"assets": []any{map[string]any{
				"asset_id": segmentID + "-photo", "sha256": strings.Repeat("a", 64),
				"url": "assets/" + segmentID + ".jpg", "media_type": "image/jpeg",
			}},
			"params": map[string]any{"width": 820, "height": 820, "position_x": 0, "position_y": 0},
		}
	}
	composition := map[string]any{
		"schema_version": editorialCompositionSchemaV1,
		"composition_id": "entity-attachments:" + memberID,
		"scene_id":       "scene-1",
		"window":         map[string]any{"start_us": 0, "duration_us": 4_500_000},
		"members": []any{map[string]any{
			"member_id": memberID, "kind": "entity", "start_us": memberStartUS, "duration_us": memberDurationUS,
			"entity_id": entityID,
			"attachments": []any{
				map[string]any{"attachment_id": "date-1955", "role": "date", "value": "1955", "position": "auto"},
			},
		}},
	}
	params := map[string]any{
		"chain_count": 2,
		"chain_segments": []any{
			chain("person:tim-cook", 0, 2_000_000),
			chain("person:grace-hopper", 2_500_000, 2_000_000),
		},
	}
	if chainCamera != "" {
		params["chain_camera"] = chainCamera
	}
	return map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1",
		"plan_id":        "chain-entity-attachment", "video_id": "chain-entity-attachment",
		"width": 1920, "height": 1080, "fps_num": 24, "fps_den": 1, "duration_ms": 4500,
		"editorial_compositions": []any{composition},
		"items": []any{map[string]any{
			"id": "chain-entity", "kind": "image_chain", "template_id": "IMAGE_CHAIN",
			"start_ms": 0, "end_ms": 4500, "params": params,
			"asset_refs": []any{
				map[string]any{"asset_id": "person:tim-cook-photo", "sha256": strings.Repeat("a", 64), "url": "assets/person:tim-cook.jpg", "media_type": "image/jpeg"},
				map[string]any{"asset_id": "person:grace-hopper-photo", "sha256": strings.Repeat("a", 64), "url": "assets/person:grace-hopper.jpg", "media_type": "image/jpeg"},
			},
		}},
	}
}

func TestCompileSemanticChainSegmentAttachmentUsesItsOwnImageAndWindow(t *testing.T) {
	raw, err := json.Marshal(chainEntityAttachmentPlan("fly_under_fade", "chain-entity:seg0", 0, 2_000_000, "person:tim-cook"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile chain segment attachment: %v", err)
	}
	var date *Layer
	for index := range result.Plan.Layers {
		if result.Plan.Layers[index].Text == "1955" {
			date = &result.Plan.Layers[index]
			break
		}
	}
	if date == nil {
		t.Fatalf("the folded date was not lowered on the chain segment: %+v", result.Plan.Layers)
	}
	if date.ID != "chain-entity:seg0:date-1955" {
		t.Fatalf("attachment layer id = %q, want the segment-scoped identity", date.ID)
	}
	// Segment 0 is 0..2000ms: the value lives exactly as long as its own card,
	// not for the whole two-card chain.
	if date.StartFrame != 0 || date.DurationFrames != 48 {
		t.Fatalf("attachment window = [%d,%d), want the segment's [0,48)", date.StartFrame, date.StartFrame+date.DurationFrames)
	}
	if len(date.Position) < 2 || len(date.Size) != 2 {
		t.Fatalf("attachment geometry = position %v size %v", date.Position, date.Size)
	}
	// 6% canvas safe inset on a 1920x1080 plan.
	if date.Position[0]-date.Size[0]/2 < 116 || date.Position[0]+date.Size[0]/2 > 1804 ||
		date.Position[1]-date.Size[1]/2 < 65 || date.Position[1]+date.Size[1]/2 > 1015 {
		t.Fatalf("attachment is outside the 6%% safe area: position=%v size=%v", date.Position, date.Size)
	}
}

// The second segment starts at 2.5s in chain-local time; the value must land on
// the frames of that segment only, next to its own card.
func TestCompileSemanticChainSecondSegmentAttachmentStaysOnItsOwnFrames(t *testing.T) {
	raw, err := json.Marshal(chainEntityAttachmentPlan("fly_under_fade", "chain-entity:seg1", 2_500_000, 2_000_000, "person:grace-hopper"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile second segment attachment: %v", err)
	}
	var date *Layer
	for index := range result.Plan.Layers {
		if result.Plan.Layers[index].Text == "1955" {
			date = &result.Plan.Layers[index]
			break
		}
	}
	if date == nil {
		t.Fatalf("the folded date was not lowered on the second segment: %+v", result.Plan.Layers)
	}
	if date.ID != "chain-entity:seg1:date-1955" {
		t.Fatalf("attachment layer id = %q, want the second segment's identity", date.ID)
	}
	if date.StartFrame != 60 || date.DurationFrames != 48 {
		t.Fatalf("attachment window = [%d,%d), want the segment's [60,108)", date.StartFrame, date.StartFrame+date.DurationFrames)
	}
}

func TestChainSegmentAttachmentFailsClosedOnUnknownSegments(t *testing.T) {
	raw, err := json.Marshal(chainEntityAttachmentPlan("fly_under_fade", "chain-entity:seg7", 0, 2_000_000, "person:tim-cook"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), "does not identify an existing semantic image item") {
		t.Fatalf("want the unknown-segment error, got %v", err)
	}
}

// A camera-pan attachment is pinned to its own segment: the value rides that
// segment's strip slot and its eased travel track, and lives for the segment's
// window. Anything else would leave it hanging off a card that has moved away.
func TestCompileSemanticCameraPanPinsSegmentAttachmentToItsStripSlot(t *testing.T) {
	cases := []struct {
		name      string
		segment   int
		memberID  string
		startUS   int64
		entityID  string
		wantStart int64
	}{
		{"first segment", 0, "chain-entity:seg0", 0, "person:tim-cook", 0},
		{"second segment", 1, "chain-entity:seg1", 2_500_000, "person:grace-hopper", 60},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compile := func(camera string) CompileResult {
				raw, err := json.Marshal(chainEntityAttachmentPlan(camera, tc.memberID, tc.startUS, 2_000_000, tc.entityID))
				if err != nil {
					t.Fatal(err)
				}
				result, err := CompileSemantic(raw)
				if err != nil {
					t.Fatalf("compile %q chain: %v", camera, err)
				}
				return result
			}
			// The handoff build is the resting safe-area box the pan must keep;
			// only the strip slot may differ.
			resting := findAttachmentTextLayer(t, compile("fly_under_fade").Plan.Layers, "1955")
			pan := compile("image_group_camera_pan_right")
			date := findAttachmentTextLayer(t, pan.Plan.Layers, "1955")
			if date.ID != tc.memberID+":date-1955" {
				t.Fatalf("pan attachment layer id = %q", date.ID)
			}
			if date.StartFrame != tc.wantStart || date.DurationFrames != 48 {
				t.Fatalf("pan attachment window = [%d,%d), want the segment's [%d,%d)", date.StartFrame, date.StartFrame+date.DurationFrames, tc.wantStart, tc.wantStart+48)
			}
			wantSlot := float64(tc.segment) * 1920
			if len(date.ChainPanOffset) != 2 || date.ChainPanOffset[0] != wantSlot || date.ChainPanOffset[1] != 0 {
				t.Fatalf("pan attachment strip slot = %v, want x=%v", date.ChainPanOffset, wantSlot)
			}
			if !sameCoordinate(date.Position[0]-wantSlot, resting.Position[0]) || !sameCoordinate(date.Position[1], resting.Position[1]) {
				t.Fatalf("pan placement %v (slot %v) is not the resting %v translated by the slot", date.Position, date.ChainPanOffset, resting.Position)
			}
			if len(date.Size) != 2 || len(resting.Size) != 2 || date.Size[0] != resting.Size[0] || date.Size[1] != resting.Size[1] {
				t.Fatalf("pan attachment box %v differs from the resting box %v", date.Size, resting.Size)
			}
			if date.TransitionIn != nil || date.Enable3D {
				t.Fatalf("pan attachment kept a per-segment entrance: %+v", date)
			}
			// Glue: the attachment's first frame carries exactly the travel the
			// image has on that same chain frame, and both end parked together.
			image := findChainPanLayer(t, pan.Plan.Layers, tc.memberID, "image")
			firstLocal := date.StartFrame - image.StartFrame
			if got, want := attachmentTrackX(t, *date, 0), attachmentTrackX(t, *image, firstLocal); got != want {
				t.Fatalf("attachment travel %v at its first frame differs from the image travel %v", got, want)
			}
			if got := attachmentTrackX(t, *date, 0); got != -wantSlot {
				t.Fatalf("attachment starts at travel %v, want the arrived slot %v", got, -wantSlot)
			}
			if got, want := attachmentLastTrackX(t, *date), attachmentLastTrackX(t, *image); got != want {
				t.Fatalf("attachment ends at travel %v, image ends at %v", got, want)
			}
		})
	}
}

// The strip is compiled blind and fitted as a whole, so the attachment must be
// placed against the box the fit produces, never the authored one.
func TestCompileSemanticCameraPanAttachmentUsesTheFittedParentBox(t *testing.T) {
	build := func(camera string) []byte {
		raw, err := json.Marshal(asEntityCardSegments(chainEntityAttachmentPlan(camera, "chain-entity:seg1", 2_500_000, 2_000_000, "person:grace-hopper")))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	panRaw := build("image_group_camera_pan_right")
	blind, err := CompileSemantic(panRaw)
	if err != nil {
		t.Fatalf("blind pan compile: %v", err)
	}
	// A landscape photo turns the authored 820x820 box into the 16:9 fit.
	sizes := make(map[string]ImageSize)
	for _, layer := range blind.Plan.Layers {
		if layer.Type == "image" {
			sizes[layer.Asset] = ImageSize{Width: 1600, Height: 900}
		}
	}
	pan, err := CompileSemanticWithAssetSizes(panRaw, sizes)
	if err != nil {
		t.Fatalf("sized pan compile: %v", err)
	}
	image := findChainPanLayer(t, pan.Plan.Layers, "chain-entity:seg1", "image")
	if len(image.Size) != 2 || image.Size[0] != 820 || image.Size[1] != 461 {
		t.Fatalf("pan card box = %v, want the 16:9 fit of the authored 820 box", image.Size)
	}
	date := findAttachmentTextLayer(t, pan.Plan.Layers, "1955")
	// The handoff choreography resolves the same final box for the same plan.
	handoff, err := CompileSemanticWithAssetSizes(build("fly_under_fade"), sizes)
	if err != nil {
		t.Fatalf("sized handoff compile: %v", err)
	}
	resting := findAttachmentTextLayer(t, handoff.Plan.Layers, "1955")
	if !sameCoordinate(date.Position[0]-date.ChainPanOffset[0], resting.Position[0]) || !sameCoordinate(date.Position[1], resting.Position[1]) {
		t.Fatalf("pan placement %v is not the fitted resting %v", date.Position, resting.Position)
	}
	if date.Size[0] != resting.Size[0] || date.Size[1] != resting.Size[1] {
		t.Fatalf("pan box %v differs from the fitted resting box %v", date.Size, resting.Size)
	}
}

// asEntityCardSegments rewrites the fixture's plain image segments into entity
// cards, the production shape whose box is fitted to the verified source aspect.
func asEntityCardSegments(plan map[string]any) map[string]any {
	for _, rawItem := range plan["items"].([]any) {
		params, _ := rawItem.(map[string]any)["params"].(map[string]any)
		for _, rawSegment := range params["chain_segments"].([]any) {
			segment := rawSegment.(map[string]any)
			segment["kind"] = "entity_image"
			segment["template_id"] = "IMAGE_ENTITY"
			segment["preset_id"] = "image_scale_in"
			segment["image_preset_id"] = "image_scale_in"
		}
	}
	return plan
}

func findAttachmentTextLayer(t *testing.T, layers []Layer, text string) *Layer {
	t.Helper()
	for index := range layers {
		if layers[index].Type == "text" && layers[index].Text == text {
			return &layers[index]
		}
	}
	t.Fatalf("no text layer carries %q: %+v", text, layers)
	return nil
}

// sameCoordinate compares plan geometry, which is accumulated through the strip
// slot arithmetic and therefore not bit-identical to the resting build.
func sameCoordinate(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func attachmentTrackX(t *testing.T, layer Layer, frame int64) float64 {
	t.Helper()
	track := animationTrack(layer.Animation, "position_x")
	if track == nil {
		t.Fatalf("layer %q has no position_x track", layer.ID)
	}
	for _, key := range track.Keyframes {
		if key.Frame == frame {
			return asFloatValue(key.Value)
		}
	}
	t.Fatalf("layer %q has no position_x key at frame %d", layer.ID, frame)
	return 0
}

func attachmentLastTrackX(t *testing.T, layer Layer) float64 {
	t.Helper()
	track := animationTrack(layer.Animation, "position_x")
	if track == nil || len(track.Keyframes) == 0 {
		t.Fatalf("layer %q has no position_x track", layer.ID)
	}
	return asFloatValue(track.Keyframes[len(track.Keyframes)-1].Value)
}

// TestChainSegmentIDRoundTrips pins the one spelling both the admission and the
// chain lowering resolve through.
func TestChainSegmentIDRoundTrips(t *testing.T) {
	id := chainSegmentID("chain-entity", 3)
	if id != "chain-entity:seg3" {
		t.Fatalf("segment id = %q", id)
	}
	base, index, ok := splitChainSegmentID(id)
	if !ok || base != "chain-entity" || index != 3 {
		t.Fatalf("split(%q) = %q/%d/%v", id, base, index, ok)
	}
	for _, invalid := range []string{"chain-entity", "chain-entity:seg", "chain-entity:segx", ":seg1", "chain-entity:seg-1"} {
		if _, _, ok := splitChainSegmentID(invalid); ok {
			t.Fatalf("%q must not parse as a segment id", invalid)
		}
	}
}
