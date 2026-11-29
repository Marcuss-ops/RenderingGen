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
			"attachments": []any{map[string]any{"attachment_id": "date", "role": "date", "value": "2024", "position": "badge"}},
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

	attachments := composition["members"].([]any)[0].(map[string]any)["attachments"].([]any)
	attachments = append(attachments, map[string]any{"attachment_id": "caption", "role": "caption", "value": "caption"})
	composition["members"].([]any)[0].(map[string]any)["attachments"] = attachments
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
