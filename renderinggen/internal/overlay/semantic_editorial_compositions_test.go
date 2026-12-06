package overlay

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/overlay/editoriallayers"
)

func editorialSummaryPlan(composition any) map[string]any {
	return map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1",
		"plan_id":        "editorial-summary-plan", "video_id": "editorial-summary-video",
		"width": 1280, "height": 720, "fps_num": 24, "fps_den": 1,
		"editorial_compositions": []any{composition},
	}
}

func validEditorialSummaryComposition() map[string]any {
	return map[string]any{
		"schema_version": "editorial_composition.v1",
		"composition_id": "summary-scene-1", "scene_id": "scene-1",
		"window": map[string]any{"start_us": 0, "duration_us": 5_000_000},
		"members": []any{
			map[string]any{
				"member_id": "scene-1-micro-summary", "kind": "summary",
				"start_us": 1_000_000, "duration_us": 3_000_000,
				"reveal": "progressive",
				"points": []any{
					map[string]any{"text": "Japan population rose sharply", "start_us": 1_000_000, "duration_us": 1_000_000},
					map[string]any{"text": "Japan population reached a record level", "start_us": 2_500_000, "duration_us": 1_500_000},
				},
			},
		},
	}
}

func TestCompileSemanticSummaryHostItemDoesNotDrawTheHost(t *testing.T) {
	plan := editorialSummaryPlan(validEditorialSummaryComposition())
	plan["duration_ms"] = 5000
	plan["items"] = []any{map[string]any{
		"id": "scene-1-micro-summary", "scene_id": "scene-1", "kind": "summary",
		"template_id": "SUMMARY", "start_ms": 1000, "end_ms": 4000,
	}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile a summary host item: %v", err)
	}
	textLayers := 0
	for _, layer := range result.Plan.Layers {
		if strings.Contains(layer.ID, "scene-1-micro-summary") {
			t.Fatalf("the summary host must not draw its own layer: %+v", layer)
		}
		if layer.Type == "text" {
			textLayers++
		}
	}
	if textLayers != 2 {
		t.Fatalf("summary text layers = %d, want the two progressive points", textLayers)
	}
}

func TestCompileSemanticEditorialSummaryUsesProgressiveRevealAndSourceTiming(t *testing.T) {
	raw, err := json.Marshal(editorialSummaryPlan(validEditorialSummaryComposition()))
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile planner summary sidecar: %v", err)
	}
	var textLayers []Layer
	for _, layer := range result.Plan.Layers {
		if layer.Type == "text" {
			textLayers = append(textLayers, layer)
		}
	}
	if len(textLayers) != 2 {
		t.Fatalf("lowered summary text layers = %d, want 2: %+v", len(textLayers), result.Plan.Layers)
	}
	wantText := []string{"Japan population rose sharply", "Japan population reached a record level"}
	wantStarts := []int64{24, 60}
	var previousY float64
	for i, layer := range textLayers {
		if strings.Join(strings.Fields(layer.Text), " ") != wantText[i] {
			t.Fatalf("summary layer %d text = %q, want exact grounded source", i, layer.Text)
		}
		if layer.StartFrame != wantStarts[i] {
			t.Fatalf("summary layer %q starts at frame %d, want %d", layer.ID, layer.StartFrame, wantStarts[i])
		}
		if layer.DurationFrames != 96-layer.StartFrame {
			t.Fatalf("summary layer %q duration=%d, want cumulative hold to frame 96", layer.ID, layer.DurationFrames)
		}
		if len(layer.Position) < 2 || (i > 0 && layer.Position[1] <= previousY) {
			t.Fatalf("progressive summary layer %q position=%v, expected distinct top-to-bottom rows", layer.ID, layer.Position)
		}
		previousY = layer.Position[1]
		if layer.Animation == nil && len(layer.TextAnimators) == 0 {
			t.Fatalf("summary layer %q has no resolved progressive motion", layer.ID)
		}
	}
}

func TestCompileSemanticTextEntityCardPlacesItsDateBelowTheCard(t *testing.T) {
	composition := map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "entity-text-date",
		"scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 5_000_000},
		"members": []any{map[string]any{
			"member_id": "entity-text", "kind": "entity", "entity_id": "person:trump",
			"start_us": 0, "duration_us": 5_000_000,
			"attachments": []any{
				map[string]any{"attachment_id": "date-2025", "role": "date", "value": "2025", "position": "below", "motion_id": "date_calendar_flip"},
			},
		}},
	}
	plan := editorialSummaryPlan(composition)
	plan["duration_ms"] = 5000
	plan["items"] = []any{map[string]any{
		"id": "entity-text", "scene_id": "scene-1", "entity_id": "person:trump", "kind": "entity_card",
		"template_id": "PERSON", "preset_id": "phrase_default", "text": "2025 Donald Trump",
		"start_ms": 0, "end_ms": 5000, "duration_ms": 5000,
		"params": map[string]any{"width": 640, "height": 140, "position_x": 960, "position_y": 480},
	}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile a text-only entity card with a date: %v", err)
	}
	var parent, date *Layer
	for index := range result.Plan.Layers {
		layer := &result.Plan.Layers[index]
		if layer.Type != "text" {
			continue
		}
		switch layer.Text {
		case "2025 Donald Trump":
			parent = layer
		case "2025":
			date = layer
		}
	}
	if parent == nil || date == nil {
		t.Fatalf("text parent and date layers missing: %+v", result.Plan.Layers)
	}
	if date.Position[1] <= parent.Position[1] {
		t.Fatalf("below date y=%v is not below the card text y=%v", date.Position[1], parent.Position[1])
	}
}

func TestCompileSemanticEditorialEntityDateAndMetricAttachmentsUseSafeArea(t *testing.T) {
	composition := map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "entity-japan",
		"scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 5_000_000},
		"members": []any{map[string]any{
			"member_id": "entity-photo", "kind": "entity", "entity_id": "entity:japan",
			"start_us": 0, "duration_us": 5_000_000,
			"attachments": []any{
				map[string]any{"attachment_id": "date-2015", "role": "date", "value": "2015", "position": "auto", "motion_id": "date_calendar_flip"},
				map[string]any{"attachment_id": "population-70m", "role": "metric", "value": "70", "unit": "million", "position": "auto", "motion_id": "metric_counter_rise"},
			},
		}},
	}
	plan := editorialSummaryPlan(composition)
	plan["duration_ms"] = 5000
	plan["items"] = []any{map[string]any{
		"id": "entity-photo", "scene_id": "scene-1", "entity_id": "entity:japan", "kind": "image",
		"template_id": "IMAGE_OVERLAY", "preset_id": "image_focus_in", "motion_id": "image_focus_reveal",
		"start_ms": 0, "end_ms": 5000, "text": "Japan",
		"asset_refs": []any{map[string]any{"asset_id": "japan-photo", "sha256": strings.Repeat("a", 64), "url": "assets/japan.jpg", "media_type": "image/jpeg"}},
		"params":     map[string]any{"width": 420, "height": 500, "position_x": 0, "position_y": -20},
	}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile attached entity data: %v", err)
	}
	byText := make(map[string]Layer)
	for _, layer := range result.Plan.Layers {
		if layer.Type == "text" && (layer.Text == "2015" || layer.Text == "70 million") {
			byText[layer.Text] = layer
		}
	}
	if len(byText) != 2 {
		t.Fatalf("date/metric attachment layers = %d, want both typed children: %+v", len(byText), result.Plan.Layers)
	}
	date, metric := byText["2015"], byText["70 million"]
	if date.ID != "entity-photo:date-2015" || metric.ID != "entity-photo:population-70m" {
		t.Fatalf("attachment identities were not preserved: date=%q metric=%q", date.ID, metric.ID)
	}
	if date.Position[1] == metric.Position[1] {
		t.Fatalf("resolver placed date and metric on the same row: date=%v metric=%v", date.Position, metric.Position)
	}
	for _, layer := range []Layer{date, metric} {
		if len(layer.Position) < 2 || len(layer.Size) != 2 || layer.Position[0]-layer.Size[0]/2 < 43 || layer.Position[0]+layer.Size[0]/2 > 1237 ||
			layer.Position[1]-layer.Size[1]/2 < 43 || layer.Position[1]+layer.Size[1]/2 > 677 {
			t.Fatalf("attachment %q is outside the 6%% canvas safe area: position=%v size=%v", layer.ID, layer.Position, layer.Size)
		}
		if layer.Animation == nil {
			t.Fatalf("attachment %q lost its declared motion", layer.ID)
		}
	}

	// A parent's existing caption is a physical obstacle. The attached date
	// must move to a different safe slot rather than competing for its row.
	entityItem := plan["items"].([]any)[0].(map[string]any)
	entityItem["entity_caption"] = "Japan"
	entityItem["params"].(map[string]any)["width"] = 340
	entityItem["params"].(map[string]any)["height"] = 360
	entityItem["params"].(map[string]any)["position_y"] = -70
	composition["members"].([]any)[0].(map[string]any)["attachments"] = []any{
		map[string]any{"attachment_id": "date-2015", "role": "date", "value": "2015", "position": "auto", "motion_id": "date_calendar_flip"},
	}
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	withCaption, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile date attached beside parent caption: %v", err)
	}
	var attachedDate, parentCaption *Layer
	for index := range withCaption.Plan.Layers {
		layer := &withCaption.Plan.Layers[index]
		if layer.Text == "2015" {
			attachedDate = layer
		}
		if layer.ID == "entity-photo:entity:caption" {
			parentCaption = layer
		}
	}
	if attachedDate == nil || parentCaption == nil {
		t.Fatalf("caption/date lowering missing: %+v", withCaption.Plan.Layers)
	}
	dateRect := editoriallayers.Rect{X: attachedDate.Position[0] - attachedDate.Size[0]/2, Y: attachedDate.Position[1] - attachedDate.Size[1]/2, Width: attachedDate.Size[0], Height: attachedDate.Size[1]}
	captionRect := editoriallayers.Rect{X: parentCaption.Position[0] - parentCaption.Size[0]/2, Y: parentCaption.Position[1] - parentCaption.Size[1]/2, Width: parentCaption.Size[0], Height: parentCaption.Size[1]}
	if dateRect.X < captionRect.X+captionRect.Width && dateRect.X+dateRect.Width > captionRect.X &&
		dateRect.Y < captionRect.Y+captionRect.Height && dateRect.Y+dateRect.Height > captionRect.Y {
		t.Fatalf("date attachment overlaps its parent caption: date=%+v caption=%+v", dateRect, captionRect)
	}

	entityItem["entity_caption"] = ""
	entityItem["params"].(map[string]any)["width"] = 1280
	entityItem["params"].(map[string]any)["height"] = 720
	entityItem["params"].(map[string]any)["position_y"] = 0
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), "attachment safe-area placement") {
		t.Fatalf("full-screen parent must fail closed when its date cannot fit: %v", err)
	}
}

func TestCompileSemanticEditorialAttachmentAdmissionIsConsistent(t *testing.T) {
	composition := map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "entity-date",
		"scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 2_000_000},
		"members": []any{map[string]any{
			"member_id": "photo", "kind": "entity", "entity_id": "entity:test",
			"start_us": 0, "duration_us": 2_000_000,
			"attachments": []any{map[string]any{"attachment_id": "date", "role": "date", "value": "2024", "position": "badge", "start_us": 500_000, "duration_us": 1_000_000}},
		}},
	}
	plan := editorialSummaryPlan(composition)
	plan["duration_ms"] = 2000
	plan["items"] = []any{map[string]any{
		"id": "photo", "scene_id": "scene-1", "entity_id": "entity:test", "kind": "image",
		"template_id": "IMAGE_OVERLAY", "preset_id": "image_focus_in", "start_ms": 0, "end_ms": 2000,
		"asset_refs": []any{map[string]any{"asset_id": "photo-asset", "sha256": strings.Repeat("b", 64), "url": "assets/photo.jpg", "media_type": "image/jpeg"}},
		"params":     map[string]any{"width": 360, "height": 260, "position_x": 0, "position_y": 0},
	}}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile badge attachment: %v", err)
	}
	var badge *Layer
	for index := range result.Plan.Layers {
		if result.Plan.Layers[index].ID == "photo:date" {
			badge = &result.Plan.Layers[index]
		}
	}
	if badge == nil || len(badge.Position) < 2 || badge.Position[0] < 43 || badge.Position[0] > 1237 || badge.Position[1] < 43 || badge.Position[1] > 677 {
		t.Fatalf("badge attachment did not compile into the safe area: %+v", badge)
	}
	// The member spans 0..2000ms while the attachment authors 500..1500ms:
	// at 24 fps that is frames [12,36), not the member's [0,48).
	if badge.StartFrame != 12 || badge.DurationFrames != 24 {
		t.Fatalf("attachment window = [%d,%d), want the authored [12,36)", badge.StartFrame, badge.StartFrame+badge.DurationFrames)
	}

	member := composition["members"].([]any)[0].(map[string]any)
	member["attachments"] = []any{map[string]any{"attachment_id": "date", "role": "date", "value": "2024", "start_us": 1_500_000, "duration_us": 1_000_000}}
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), "escapes its parent image timing") {
		t.Fatalf("attachment outside its parent image must fail closed: %v", err)
	}

	member["attachments"] = []any{
		map[string]any{"attachment_id": "date", "role": "date", "value": "2024", "position": "badge"},
		map[string]any{"attachment_id": "caption", "role": "caption", "value": "caption"},
	}
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), "role caption is not supported") {
		t.Fatalf("caption plus date must fail closed during admission: %v", err)
	}

	// An ordinary image plan without an editorial sidecar keeps the legacy
	// layer set; editorial attachments remain strictly opt-in.
	delete(plan, "editorial_compositions")
	raw, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("compile image-only plan: %v", err)
	}
	for _, layer := range legacy.Plan.Layers {
		if layer.ID == "photo:date" || layer.ID == "photo:caption" {
			t.Fatalf("image-only plan unexpectedly gained editorial layer %q", layer.ID)
		}
	}
}

func TestCompileSemanticEditorialMapCalloutFollowsBakedCamera(t *testing.T) {
	plan := cameraMapPlan()
	item := plan["items"].([]any)[0].(map[string]any)
	item["scene_id"] = "scene-1"
	item["asset_refs"] = append(item["asset_refs"].([]any), map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "url": "assets/maps/pin-photo.jpg", "media_type": "image/jpeg"})
	composition := map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "map-callout-test", "scene_id": "scene-1",
		"window": map[string]any{"start_us": 0, "duration_us": 3_000_000},
		"members": []any{map[string]any{
			"member_id": "map", "kind": "map", "start_us": 0, "duration_us": 3_000_000,
			"pins": []any{map[string]any{"pin_id": "first", "latitude": 0.0, "longitude": 0.0,
				"callout": map[string]any{"kind": "photo", "asset": map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "media_type": "image/jpeg"}, "connector": "leader", "placement": "auto", "choreography": "image_focus_reveal"}}},
		}},
	}
	plan["editorial_compositions"] = []any{composition}
	result, err := compileMapTestPlan(t, plan)
	if err != nil {
		t.Fatalf("compile camera-aware map callout: %v", err)
	}
	var card, leader *Layer
	for index := range result.Plan.Layers {
		layer := &result.Plan.Layers[index]
		if layer.ID == "map:callout:first" {
			card = layer
		}
		if layer.ID == "map:callout:first:leader" {
			leader = layer
		}
	}
	if card == nil || leader == nil || !card.ScreenSpace || card.Enable3D || card.Asset == "" || card.StartFrame != 0 || card.DurationFrames != 90 {
		t.Fatalf("callout did not lower to a map-synchronized screen-space photo card: card=%+v leader=%+v", card, leader)
	}
	if leader.Animation == nil || len(leader.Animation.Tracks) != 4 || leader.ScreenSpace != true || leader.Enable3D {
		t.Fatalf("leader did not lower to four native screen-space transform tracks: %+v", leader)
	}
	for _, track := range leader.Animation.Tracks {
		if len(track.Keyframes) != 90 {
			t.Fatalf("leader track %s has %d samples, want 90", track.Property, len(track.Keyframes))
		}
	}
	xTrack := leader.Animation.Tracks[0].Keyframes
	if xTrack[0].Value == xTrack[len(xTrack)-1].Value {
		t.Fatalf("leader position_x did not follow the moving camera: %+v", xTrack)
	}
	cardX, cardY := card.Position[0]+640, card.Position[1]+360
	if cardX-card.Size[0]/2 < 43 || cardX+card.Size[0]/2 > 1237 || cardY-card.Size[1]/2 < 43 || cardY+card.Size[1]/2 > 677 {
		t.Fatalf("callout card is outside the safe area: position=%v size=%v", card.Position, card.Size)
	}

	for name, mutate := range map[string]func(map[string]any){
		"missing pin": func(comp map[string]any) {
			comp["members"].([]any)[0].(map[string]any)["pins"].([]any)[0].(map[string]any)["pin_id"] = "missing"
		},
		"unverified asset": func(comp map[string]any) {
			comp["members"].([]any)[0].(map[string]any)["pins"].([]any)[0].(map[string]any)["callout"].(map[string]any)["asset"].(map[string]any)["sha256"] = strings.Repeat("e", 64)
		},
		"duplicate pin callout": func(comp map[string]any) {
			member := comp["members"].([]any)[0].(map[string]any)
			member["pins"] = append(member["pins"].([]any), member["pins"].([]any)[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := cameraMapPlan()
			mapItem := bad["items"].([]any)[0].(map[string]any)
			mapItem["asset_refs"] = append(mapItem["asset_refs"].([]any), map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "url": "assets/maps/pin-photo.jpg", "media_type": "image/jpeg"})
			copy := map[string]any{"schema_version": "editorial_composition.v1", "composition_id": "invalid-map-callout", "scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 3_000_000}, "members": []any{map[string]any{"member_id": "map", "kind": "map", "start_us": 0, "duration_us": 3_000_000, "pins": []any{map[string]any{"pin_id": "first", "latitude": 0.0, "longitude": 0.0, "callout": map[string]any{"kind": "photo", "asset": map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "media_type": "image/jpeg"}, "connector": "leader", "placement": "auto", "choreography": "image_focus_reveal"}}}}}}
			mutate(copy)
			bad["editorial_compositions"] = []any{copy}
			if _, err := compileMapTestPlan(t, bad); err == nil {
				t.Fatal("invalid map callout must fail closed")
			}
		})
	}
}

func TestEditorialSummarySidecarFailsClosedOnUnsupportedOrForgedData(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{
			name: "unknown member field",
			mutate: func(comp map[string]any) {
				comp["unexpected"] = true
			},
			want: "unknown field",
		},
		{
			name: "unsupported member kind",
			mutate: func(comp map[string]any) {
				comp["members"].([]any)[0].(map[string]any)["kind"] = "chart"
			},
			want: "progressive summary",
		},
		{
			name: "out of scene source point",
			mutate: func(comp map[string]any) {
				points := comp["members"].([]any)[0].(map[string]any)["points"].([]any)
				points[1].(map[string]any)["start_us"] = 4_500_000
			},
			want: "scene window|ordered",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			composition := validEditorialSummaryComposition()
			test.mutate(composition)
			raw, err := json.Marshal(editorialSummaryPlan(composition))
			if err != nil {
				t.Fatal(err)
			}
			_, err = CompileSemantic(raw)
			if err == nil {
				t.Fatal("expected invalid editorial composition to be rejected")
			}
			for _, alternative := range strings.Split(test.want, "|") {
				if strings.Contains(err.Error(), alternative) {
					return
				}
			}
			t.Fatalf("error %q did not contain any of %q", err, test.want)
		})
	}
}

// A parent window that is empty or inverted needs no term of its own in the
// editorial child-window gates: the member window reaching those gates is
// already a real interval (positive duration_us, no overflowing end), so it can
// never fit inside an empty or inverted parent. These cases pin the implication
// that lets the containment comparison stand alone.
func TestEditorialChildWindowGateCatchesDegenerateParentWindows(t *testing.T) {
	for _, test := range []struct {
		name           string
		startMS, endMS int64
		plan           func(startMS, endMS int64) map[string]any
		want           string
	}{
		{"map callout with empty parent", 0, 0, degenerateMapCalloutPlan, "escapes its map item timing"},
		{"map callout with inverted parent", 2000, 1000, degenerateMapCalloutPlan, "escapes its map item timing"},
		{"entity attachment with empty parent", 0, 0, degenerateEntityAttachmentPlan, "escapes its parent image timing"},
		{"entity attachment with inverted parent", 2000, 1000, degenerateEntityAttachmentPlan, "escapes its parent image timing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(test.plan(test.startMS, test.endMS))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := CompileSemantic(raw); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("degenerate parent %d..%d must be rejected by containment, got %v", test.startMS, test.endMS, err)
			}
		})
	}
}

func degenerateMapCalloutPlan(startMS, endMS int64) map[string]any {
	plan := cameraMapPlan()
	item := plan["items"].([]any)[0].(map[string]any)
	item["scene_id"], item["start_ms"], item["end_ms"] = "scene-1", startMS, endMS
	item["asset_refs"] = append(item["asset_refs"].([]any), map[string]any{
		"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "url": "assets/maps/pin-photo.jpg", "media_type": "image/jpeg",
	})
	plan["editorial_compositions"] = []any{map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "degenerate-map-callout", "scene_id": "scene-1",
		"window": map[string]any{"start_us": 0, "duration_us": 3_000_000},
		"members": []any{map[string]any{
			"member_id": "map", "kind": "map", "start_us": 0, "duration_us": 3_000_000,
			"pins": []any{map[string]any{
				"pin_id": "first", "latitude": 0.0, "longitude": 0.0,
				"callout": map[string]any{
					"kind": "photo", "asset": map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "media_type": "image/jpeg"},
					"connector": "leader", "placement": "auto", "choreography": "image_focus_reveal",
				},
			}},
		}},
	}}
	return plan
}

func degenerateEntityAttachmentPlan(startMS, endMS int64) map[string]any {
	composition := map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "degenerate-entity-attachment",
		"scene_id": "scene-1", "window": map[string]any{"start_us": 0, "duration_us": 2_000_000},
		"members": []any{map[string]any{
			"member_id": "photo", "kind": "entity", "entity_id": "entity:test",
			"start_us": 0, "duration_us": 2_000_000,
			"attachments": []any{map[string]any{"attachment_id": "date", "role": "date", "value": "2024"}},
		}},
	}
	plan := editorialSummaryPlan(composition)
	plan["duration_ms"] = 2000
	plan["items"] = []any{map[string]any{
		"id": "photo", "scene_id": "scene-1", "entity_id": "entity:test", "kind": "image",
		"template_id": "IMAGE_OVERLAY", "preset_id": "image_focus_in", "start_ms": startMS, "end_ms": endMS,
		"asset_refs": []any{map[string]any{"asset_id": "photo-asset", "sha256": strings.Repeat("b", 64), "url": "assets/photo.jpg", "media_type": "image/jpeg"}},
		"params":     map[string]any{"width": 360, "height": 260, "position_x": 0, "position_y": 0},
	}}
	return plan
}

// staticMapCalloutPlan is the static-plate counterpart of cameraMapPlan: no
// camera_move, so the callout anchors on the resolved raster pin instead of a
// baked pose sequence.
func staticMapCalloutPlan(callout map[string]any) map[string]any {
	plan := georeferencedMapPlan(0, 0)
	item := plan["items"].([]any)[0].(map[string]any)
	item["scene_id"] = "scene-1"
	item["asset_refs"] = append(item["asset_refs"].([]any), map[string]any{
		"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64),
		"url": "assets/maps/pin-photo.jpg", "media_type": "image/jpeg",
	})
	plan["editorial_compositions"] = []any{map[string]any{
		"schema_version": "editorial_composition.v1", "composition_id": "static-map-callout", "scene_id": "scene-1",
		"window": map[string]any{"start_us": 0, "duration_us": 3_000_000},
		"members": []any{map[string]any{
			"member_id": "map", "kind": "map", "start_us": 0, "duration_us": 3_000_000,
			"pins": []any{map[string]any{"pin_id": "target", "latitude": 0.0, "longitude": 0.0, "callout": callout}},
		}},
	}}
	return plan
}

func staticMapCallout(extra map[string]any) map[string]any {
	callout := map[string]any{
		"kind":      "photo",
		"asset":     map[string]any{"asset_id": "pin-photo", "sha256": strings.Repeat("d", 64), "media_type": "image/jpeg"},
		"connector": "leader", "placement": "auto", "choreography": "image_focus_reveal",
	}
	for key, value := range extra {
		callout[key] = value
	}
	return callout
}

// TestCompileSemanticEditorialMapCalloutOnStaticMapHonorsAuthoredBoxTimingAndMotion
// pins the three gaps the callout lowering had: a static plate was rejected,
// the authored box was ignored, the choreography was decoded but never applied,
// and the callout always inherited the whole map window.
func TestCompileSemanticEditorialMapCalloutOnStaticMapHonorsAuthoredBoxTimingAndMotion(t *testing.T) {
	plan := staticMapCalloutPlan(staticMapCallout(map[string]any{
		"width": 300.0, "height": 180.0, "start_us": 1_000_000, "duration_us": 1_000_000,
	}))
	result, err := compileMapTestPlan(t, plan)
	if err != nil {
		t.Fatalf("compile static-map callout: %v", err)
	}
	var card, leader *Layer
	for index := range result.Plan.Layers {
		layer := &result.Plan.Layers[index]
		switch layer.ID {
		case "map:callout:target":
			card = layer
		case "map:callout:target:leader":
			leader = layer
		}
	}
	if card == nil || leader == nil {
		t.Fatalf("static callout did not lower: card=%+v leader=%+v", card, leader)
	}
	if card.StartFrame != 30 || card.DurationFrames != 30 {
		t.Fatalf("callout window = [%d,%d), want the authored second [30,60)", card.StartFrame, card.StartFrame+card.DurationFrames)
	}
	if len(card.Size) < 2 || card.Size[0] != 300 || card.Size[1] != 180 {
		t.Fatalf("callout box = %v, want the authored 300x180", card.Size)
	}
	if card.Animation == nil || len(card.Animation.Tracks) == 0 {
		t.Fatalf("declared choreography was not applied to the card: %+v", card.Animation)
	}
	if !card.ScreenSpace || card.Enable3D {
		t.Fatalf("a photo callout must stay a screen-space 2D card: screen_space=%v enable_3d=%v", card.ScreenSpace, card.Enable3D)
	}
	if leader.Animation == nil || len(leader.Animation.Tracks) != 4 {
		t.Fatalf("leader did not lower to four transform tracks: %+v", leader.Animation)
	}
	for _, track := range leader.Animation.Tracks {
		if len(track.Keyframes) != 30 {
			t.Fatalf("static leader track %s has %d samples, want 30", track.Property, len(track.Keyframes))
		}
	}
	xTrack := leader.Animation.Tracks[0].Keyframes
	if xTrack[0].Value != xTrack[len(xTrack)-1].Value {
		t.Fatalf("a static plate must not drift the leader endpoint: %+v", xTrack)
	}
}

// TestEditorialMapCalloutAcceptsBothPublishedConnectors pins the contract's
// canonical connector name. PipelineGen emits `leader_line` (ConnectorLeader)
// and the shared corpus uses it, but this worker used to admit only `leader`,
// so a corpus-conformant composition was rejected. Both spellings must lower to
// the same card and the same leader tracks.
func TestEditorialMapCalloutAcceptsBothPublishedConnectors(t *testing.T) {
	for _, connector := range []string{"leader", "leader_line"} {
		t.Run(connector, func(t *testing.T) {
			result, err := compileMapTestPlan(t, staticMapCalloutPlan(staticMapCallout(map[string]any{"connector": connector})))
			if err != nil {
				t.Fatalf("connector %q is part of the published contract but was rejected: %v", connector, err)
			}
			var card, leader *Layer
			for index := range result.Plan.Layers {
				layer := &result.Plan.Layers[index]
				switch layer.ID {
				case "map:callout:target":
					card = layer
				case "map:callout:target:leader":
					leader = layer
				}
			}
			if card == nil || leader == nil {
				t.Fatalf("connector %q did not lower a card and a leader: card=%+v leader=%+v", connector, card, leader)
			}
			if leader.Animation == nil || len(leader.Animation.Tracks) != 4 {
				t.Fatalf("connector %q must draw the same four-track leader: %+v", connector, leader.Animation)
			}
		})
	}
}

func TestEditorialMapCalloutBoxAndWindowFailClosed(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
		want  string
	}{
		{"unsupported connector", map[string]any{"connector": "elbow"}, "unsupported photo callout"},
		{"half box", map[string]any{"width": 300.0, "height": 0.0}, "callout box"},
		{"tiny box", map[string]any{"width": 10.0, "height": 10.0}, "callout box"},
		{"half window", map[string]any{"start_us": 1_000_000}, "callout window"},
		{"window escapes map", map[string]any{"start_us": 2_500_000, "duration_us": 1_000_000}, "escapes its map item window"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileMapTestPlan(t, staticMapCalloutPlan(staticMapCallout(tc.extra)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}
