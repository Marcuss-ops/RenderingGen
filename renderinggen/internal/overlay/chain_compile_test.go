package overlay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// One phrase_chain item must lower to one layer per segment inside the same
// pass, each keeping its own motion, with the fly-under + fade transition on
// every non-first segment.
func TestCompilePhraseChainExpandsSegments(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-test","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-1","kind":"phrase_chain","template_id":"PHRASE_CHAIN","preset_id":"phrase_default",
		"motion_id":"phrase_apple_clean_01_blur_soft_reveal","text":"FIRST",
		"start_ms":0,"end_ms":4000,
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_segments":[
			{"text":"FIRST","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":0,"duration_us":2000000},
			{"text":"SECOND","motion_id":"soft_edge_spotlight_dissolve","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":2000000,"duration_us":2000000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic chain: %v", err)
	}
	layers := result.Plan.Layers
	if len(layers) < 2 {
		rawPlan, _ := json.Marshal(result.Plan)
		t.Fatalf("want >= 2 layers for 2 segments, got %d: %s", len(layers), rawPlan)
	}
	var first, second *Layer
	for i := range layers {
		if strings.Contains(layers[i].ID, "seg0") && first == nil {
			first = &layers[i]
		}
		if strings.Contains(layers[i].ID, "seg1") && second == nil {
			second = &layers[i]
		}
	}
	if first == nil || second == nil {
		t.Fatalf("segment layers not found: %+v", layers)
	}
	if first.Text != "FIRST" || second.Text != "SECOND" {
		t.Fatalf("segment texts = %q/%q", first.Text, second.Text)
	}
	if first.TransitionIn != nil {
		t.Fatalf("first segment must enter with its own motion, no transition: %+v", first.TransitionIn)
	}
	if second.TransitionIn == nil {
		t.Fatal("non-first chain segment must carry the fly-under dip + fade transition")
	}
	if second.TransitionIn.Kind != "fly_under_fade" {
		t.Fatalf("chain handoff transition = %q, want fly_under_fade", second.TransitionIn.Kind)
	}
	if dip, ok := second.TransitionIn.Params["dip_px"]; !ok || dip != 60.0 {
		t.Fatalf("chain handoff dip_px = %v, want 60.0", second.TransitionIn.Params["dip_px"])
	}
	if second.TransitionIn.DurationFrames < 1 || second.TransitionIn.DurationFrames > second.DurationFrames {
		t.Fatalf("chain handoff duration %d escapes the segment (%d frames)", second.TransitionIn.DurationFrames, second.DurationFrames)
	}
	if second.StartFrame <= first.StartFrame {
		t.Fatalf("segments must be ordered in time: %d vs %d", first.StartFrame, second.StartFrame)
	}
}

func TestSemanticItemFramesUseCanonicalMicrosecondsWhenPresent(t *testing.T) {
	startUS, durationUS := int64(100_500), int64(105_500)
	item := semanticItem{StartMS: 101, EndMS: 207, StartUS: &startUS, DurationUS: &durationUS}
	start, end := itemFrames(item, 24, 1)
	wantStart, wantEnd := usFrames(startUS, startUS+durationUS, 24, 1)
	if start != wantStart || end != wantEnd {
		t.Fatalf("item frames=[%d,%d), want direct microsecond frames [%d,%d)", start, end, wantStart, wantEnd)
	}
	legacy := semanticItem{StartMS: 101, EndMS: 207}
	legacyStart, legacyEnd := itemFrames(legacy, 24, 1)
	wantLegacyStart, wantLegacyEnd := msFrames(101, 207, 24, 1)
	if legacyStart != wantLegacyStart || legacyEnd != wantLegacyEnd {
		t.Fatalf("legacy frames=[%d,%d), want millisecond compatibility [%d,%d)", legacyStart, legacyEnd, wantLegacyStart, wantLegacyEnd)
	}
}

// A mixed_chain carrying one image segment + one text segment must lower to
// both an image layer and a text layer inside the same pass, with the
// fly-under fade on the second segment.
func TestCompileMixedChainExpandsImageAndText(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-mixed","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-mixed-1","kind":"mixed_chain","template_id":"MIXED_CHAIN","preset_id":"phrase_default",
		"motion_id":"phrase_apple_clean_01_blur_soft_reveal","text":"LA FRASE",
		"start_ms":10000,"end_ms":15000,
		"asset_refs":[{"asset_id":"img-1","url":"https://example/img.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"}],
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_segments":[
			{"text":"","motion_id":"image_focus_reveal","preset_id":"image_scale_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":10000000,"duration_us":5000000,"asset_id":"img-1"},
			{"text":"LA FRASE","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":12000000,"duration_us":3000000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic mixed chain: %v", err)
	}
	hasImage, hasText := false, false
	for i := range result.Plan.Layers {
		l := result.Plan.Layers[i]
		if l.Type == "image" {
			hasImage = true
		}
		if l.Text == "LA FRASE" {
			hasText = true
		}

	}
	if !hasImage || !hasText {
		rawPlan, _ := json.Marshal(result.Plan)
		t.Fatalf("mixed chain needs image+text, got %s", rawPlan)
	}
}

// A sequential mixed_chain carrying two date-card segments is the shape the
// planner emits for nearby dates. Both cards must lower through the date
// compiler, in order, with the fly-under handoff on the second segment.
func TestCompileSequentialMixedChainRendersDateSegments(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-dates","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"duration_ms":7000,"items":[{
		"id":"chain-dates-1","kind":"mixed_chain","template_id":"MIXED_CHAIN",
		"start_ms":1000,"end_ms":6600,
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_gap_us":400000,"chain_motions":["date_calendar_flip","date_calendar_flip"],"chain_segments":[
			{"text":"3 giugno 2007","motion_id":"date_calendar_flip","preset_id":"phrase_default","template_id":"TIMELINE_DATE_CARD","kind":"number","start_us":1000000,"duration_us":2500000},
			{"text":"14 ottobre 2010","motion_id":"date_calendar_flip","preset_id":"phrase_default","template_id":"TIMELINE_DATE_CARD","kind":"number","start_us":3900000,"duration_us":2500000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic date chain: %v", err)
	}
	var first, second *Layer
	for i := range result.Plan.Layers {
		layer := &result.Plan.Layers[i]
		switch layer.Text {
		case "3 giugno 2007":
			first = layer
		case "14 ottobre 2010":
			second = layer
		}
	}
	if first == nil || second == nil {
		rawPlan, _ := json.Marshal(result.Plan.Layers)
		t.Fatalf("both date cards need a layer, got %s", rawPlan)
	}
	if second.StartFrame <= first.StartFrame {
		t.Fatalf("date segments must be ordered in time: %d vs %d", first.StartFrame, second.StartFrame)
	}
	if first.CumulativeSnapshotChainID != "" {
		t.Fatalf("sequential date chain must not carry cumulative snapshots: %+v", first)
	}
	if dip, ok := second.TransitionIn.Params["dip_px"]; !ok || dip != 60.0 {
		t.Fatalf("date chain handoff dip_px = %v, want 60.0", dip)
	}
}

func TestCompileCumulativeImageDatePhraseChainKeepsEarlierLayers(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"cumulative-canary","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"duration_ms":9000,"items":[{
		"id":"cumulative-canary","kind":"mixed_chain","template_id":"MIXED_CHAIN","start_ms":0,"end_ms":9000,
		"asset_refs":[{"asset_id":"totti-photo","url":"https://example/totti.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"}],
		"params":{"chain_mode":"cumulative","chain_background":"previous_settled_png_blurred","chain_background_blur_px":12,"chain_cross_group":true,"chain_preserve_timing":true,"chain_preserve_motion":true,"chain_segments":[
			{"text":"","group_id":"image-group","subgroup_id":"photo","motion_id":"image_focus_reveal","preset_id":"image_focus_in","template_id":"image_popup","kind":"entity_image","entity_id":"person:francesco-totti","start_us":0,"duration_us":3000000,"asset_id":"totti-photo"},
			{"text":"1992","group_id":"date-group","subgroup_id":"year","motion_id":"date_calendar_flip","preset_id":"phrase_default","template_id":"TIMELINE_DATE_CARD","kind":"timeline_date","start_us":3000000,"duration_us":3000000},
			{"text":"Un momento decisivo","group_id":"phrase-group","subgroup_id":"important","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":6000000,"duration_us":3000000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic cumulative chain: %v", err)
	}
	var image, imageSettled, date, dateSettled, phrase, phraseSettled *Layer
	for i := range result.Plan.Layers {
		layer := &result.Plan.Layers[i]
		switch {
		case layer.Type == "image" && strings.HasSuffix(layer.ID, "__cumulative_settled"):
			imageSettled = layer
		case layer.Type == "image":
			image = layer
		case layer.Text == "1992" && strings.HasSuffix(layer.ID, "__cumulative_settled"):
			dateSettled = layer
		case layer.Text == "1992":
			date = layer
		case strings.HasPrefix(layer.Text, "Un momento decisivo") && strings.HasSuffix(layer.ID, "__cumulative_settled"):
			phraseSettled = layer
		case layer.Text == "Un momento decisivo":
			phrase = layer
		}
	}
	if image == nil || imageSettled == nil || date == nil || dateSettled == nil || phrase == nil || phraseSettled == nil {
		t.Fatalf("cumulative canary layers missing: %+v", result.Plan.Layers)
	}
	if image.CumulativeSnapshotChainID != "cumulative-canary" || image.CumulativeSnapshotSegmentIndex != 0 || image.CumulativeSnapshotBlurPx != 12 {
		t.Fatalf("image snapshot metadata = %+v, want chain segment 0 with 12px blur", image)
	}
	if date.CumulativeSnapshotSegmentIndex != 1 || phrase.CumulativeSnapshotSegmentIndex != 2 {
		t.Fatalf("cumulative snapshot segment identity was lost: date=%+v phrase=%+v", date, phrase)
	}
	if image.StartFrame != 0 || image.DurationFrames >= 72 {
		t.Fatalf("image entrance window = %d+%d, want it to stop at its settled frame before the date", image.StartFrame, image.DurationFrames)
	}
	if imageSettled.StartFrame > 72 || imageSettled.StartFrame+imageSettled.DurationFrames != 216 {
		t.Fatalf("settled image window = %d+%d, want it to cover frames 72..215", imageSettled.StartFrame, imageSettled.DurationFrames)
	}
	if date.StartFrame != 72 || date.DurationFrames >= 72 {
		t.Fatalf("date entrance window = %d+%d, want its original entrance before the settled hold", date.StartFrame, date.DurationFrames)
	}
	if dateSettled.StartFrame > 144 || dateSettled.StartFrame+dateSettled.DurationFrames != 216 {
		t.Fatalf("settled date window = %d+%d, want it to cover frames 144..215", dateSettled.StartFrame, dateSettled.DurationFrames)
	}
	if phrase.StartFrame != 144 || phraseSettled.StartFrame > 216 || phraseSettled.StartFrame+phraseSettled.DurationFrames != 216 {
		t.Fatalf("phrase visibility windows = live %d+%d, settled %d+%d; want coverage through frame 215", phrase.StartFrame, phrase.DurationFrames, phraseSettled.StartFrame, phraseSettled.DurationFrames)
	}
	if image.Animation == nil || date.Animation == nil || phrase.Animation == nil {
		t.Fatalf("each segment must keep its authored entrance animation: image=%v date=%v phrase=%v", image.Animation, date.Animation, phrase.Animation)
	}
	if imageSettled.Animation == nil || dateSettled.Animation == nil || phraseSettled.Animation == nil {
		t.Fatalf("settled layers must freeze each authored visual state")
	}
	if imageSettled.Animation.Tracks[0].Keyframes[0].Frame != 0 || len(imageSettled.Animation.Tracks[0].Keyframes) != 1 {
		t.Fatalf("settled image track is not frozen: %+v", imageSettled.Animation.Tracks[0])
	}
	if date.Position[0] != 640 || date.Position[1] != 360 {
		t.Fatalf("date position=%v, want canvas center [640,360]", date.Position)
	}
	for _, layer := range []*Layer{image, imageSettled, date, dateSettled, phrase, phraseSettled} {
		if layer.TransitionIn != nil {
			t.Fatalf("cumulative composition must not apply legacy handoff to %s: %+v", layer.ID, layer.TransitionIn)
		}
	}
}

// An image that introduces a different overlay is the hero of the transition:
// it fills most of the frame (a deterministic 75..99%) instead of the 480px
// card, so it can become the backdrop of the next overlay.
func TestCompileCumulativeHeroImageFillsMostOfTheFrameBeforeADate(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"hero-chain","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"duration_ms":6000,"items":[{
		"id":"hero-chain","kind":"mixed_chain","template_id":"MIXED_CHAIN","start_ms":0,"end_ms":6000,
		"asset_refs":[{"asset_id":"photo","url":"https://example/photo.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"}],
		"params":{"chain_mode":"cumulative","chain_background":"previous_settled_png_blurred","chain_background_blur_px":12,"chain_cross_group":true,"chain_preserve_timing":true,"chain_preserve_motion":true,"chain_segments":[
			{"text":"","motion_id":"image_focus_reveal","preset_id":"image_focus_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":0,"duration_us":3000000,"asset_id":"photo"},
			{"text":"1992","motion_id":"date_calendar_flip","preset_id":"phrase_default","template_id":"TIMELINE_DATE_CARD","kind":"timeline_date","start_us":3000000,"duration_us":3000000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic hero chain: %v", err)
	}
	var hero *Layer
	for i := range result.Plan.Layers {
		layer := &result.Plan.Layers[i]
		if layer.Type == "image" && strings.Contains(layer.ID, ":seg0") && !strings.HasSuffix(layer.ID, "__cumulative_settled") {
			hero = layer
		}
	}
	if hero == nil {
		t.Fatalf("hero image layer not found: %+v", result.Plan.Layers)
	}
	if hero.Fit != FitCover {
		t.Fatalf("hero fit = %q, want cover", hero.Fit)
	}
	if len(hero.Position) != 2 || hero.Position[0] != 0 || hero.Position[1] != 0 {
		t.Fatalf("hero must be centred, position=%v", hero.Position)
	}
	if hero.BoxWidth < 1280*75/100 || hero.BoxWidth > 1280 {
		t.Fatalf("hero width = %d, want 75..100%% of the 1280px canvas", hero.BoxWidth)
	}
	if hero.BoxHeight < 720*75/100 || hero.BoxHeight > 720 {
		t.Fatalf("hero height = %d, want 75..100%% of the 720px canvas", hero.BoxHeight)
	}
}

// Two images are the normal image run, not a transition: neither of them takes
// the hero size.
func TestCompileCumulativeImageRunKeepsTheCardGeometry(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"image-run","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"duration_ms":6000,"items":[{
		"id":"image-run","kind":"image_chain","template_id":"IMAGE_CHAIN","start_ms":0,"end_ms":6000,
		"asset_refs":[
			{"asset_id":"one","url":"https://example/one.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"},
			{"asset_id":"two","url":"https://example/two.jpg","sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","media_type":"image/jpeg"}
		],
		"params":{"chain_mode":"cumulative","chain_background":"previous_settled_png_blurred","chain_background_blur_px":12,"chain_cross_group":true,"chain_preserve_timing":true,"chain_preserve_motion":true,"chain_segments":[
			{"text":"","motion_id":"image_focus_reveal","preset_id":"image_focus_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":0,"duration_us":3000000,"asset_id":"one"},
			{"text":"","motion_id":"image_focus_reveal","preset_id":"image_focus_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":3000000,"duration_us":3000000,"asset_id":"two"}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic image run: %v", err)
	}
	for i := range result.Plan.Layers {
		layer := &result.Plan.Layers[i]
		if layer.Type != "image" || strings.Contains(layer.ID, "__cumulative_settled") || !strings.Contains(layer.ID, ":seg") {
			continue
		}
		if layer.BoxWidth != 480 || layer.BoxHeight != 480 {
			t.Fatalf("image run segment %q box=%dx%d, want the 480px card", layer.ID, layer.BoxWidth, layer.BoxHeight)
		}
	}
}

// PipelineGen mirrors the first segment's preset onto the chain container. An
// image-first mixed chain therefore carries image_fade_in on a mixed_chain, but
// the container itself has no preset: the image and text segments own theirs.
func TestCompileMixedChainIgnoresImagePresetOnContainer(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-mixed-image-first","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-mixed-image-first","kind":"mixed_chain","template_id":"MIXED_CHAIN","preset_id":"image_fade_in",
		"text":"Evander Holyfield difende il titolo","start_ms":0,"end_ms":5000,
		"asset_refs":[{"asset_id":"img-1","url":"https://example/img.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"}],
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_segments":[
			{"text":"","motion_id":"image_fade_reveal","preset_id":"image_fade_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":0,"duration_us":2500000,"asset_id":"img-1"},
			{"text":"Evander Holyfield difende il titolo","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":2900000,"duration_us":2100000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic image-first mixed chain: %v", err)
	}
	hasImage, hasText := false, false
	for i := range result.Plan.Layers {
		layer := result.Plan.Layers[i]
		if layer.Type == "image" {
			hasImage = true
		}
		if layer.Type == "text" && layer.Text != "" {
			hasText = true
		}
	}
	if !hasImage || !hasText {
		rawPlan, _ := json.Marshal(result.Plan)
		t.Fatalf("image-first mixed chain needs image+text, got %s", rawPlan)
	}
}

// A mixed_chain with a number segment lowers it through the text path with
// its own motion and the fly-under fade.
func TestCompileMixedChainExpandsNumberSegment(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-number","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-num-1","kind":"mixed_chain","template_id":"MIXED_CHAIN","preset_id":"phrase_default",
		"motion_id":"phrase_apple_clean_01_blur_soft_reveal","text":"FIRST",
		"start_ms":0,"end_ms":4000,
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_segments":[
			{"text":"FIRST","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":0,"duration_us":2000000},
			{"text":"42","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"NUMBER","kind":"number","start_us":2000000,"duration_us":2000000}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic mixed number chain: %v", err)
	}
	found := false
	for i := range result.Plan.Layers {
		if result.Plan.Layers[i].Text == "42" {
			found = true
			if result.Plan.Layers[i].TransitionIn == nil || result.Plan.Layers[i].TransitionIn.Kind != "fly_under_fade" {
				t.Fatalf("number segment must carry the fly-under handoff transition: %+v", result.Plan.Layers[i].TransitionIn)
			}
		}
	}
	if !found {
		t.Fatalf("number segment layer not found: %+v", result.Plan.Layers)
	}
}

// A map_chain with two map segments lowers grounded map layers for both.
func TestCompileMapChainExpandsMapSegments(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-map","video_id":"v","width":1280,"height":720,"fps_num":30,"fps_den":1,"items":[{
		"id":"chain-map-1","kind":"map_chain","template_id":"MAP_CHAIN",
		"start_ms":0,"end_ms":6000,
		"asset_refs":[{"asset_id":"basemap","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","url":"assets/maps/plate.png","media_type":"image/png"}],
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"chain_segments":[
			{"motion_id":"image_fade_reveal","template_id":"MAP","kind":"map","start_us":0,"duration_us":3000000,
			 "assets":[{"asset_id":"basemap","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","url":"assets/maps/plate.png","media_type":"image/png"}],
			 "map":{"provider":"local","source_id":"certified-plate","source_license":"operator-supplied","center":{"latitude":0.0,"longitude":0.0},"zoom":8,"width":1280,"height":720,"attribution":"Map data supplied by operator","motion_id":"image_fade_reveal","pins":[{"id":"target","label":"Target","latitude":0.0,"longitude":0.0,"color":"#E11D48","radius_px":12.0}]}},
			{"motion_id":"image_fade_reveal","template_id":"MAP","kind":"map","start_us":3000000,"duration_us":3000000,
			 "assets":[{"asset_id":"basemap","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","url":"assets/maps/plate.png","media_type":"image/png"}],
			 "map":{"provider":"local","source_id":"certified-plate","source_license":"operator-supplied","center":{"latitude":0.0,"longitude":0.05},"zoom":8,"width":1280,"height":720,"attribution":"Map data supplied by operator","motion_id":"image_fade_reveal","pins":[{"id":"target2","label":"Target 2","latitude":0.0,"longitude":0.05,"color":"#E11D48","radius_px":12.0}]}}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic map chain: %v", err)
	}
	if len(result.Plan.Layers) < 2 {
		rawPlan, _ := json.Marshal(result.Plan)
		t.Fatalf("want map layers for both segments, got %d: %s", len(result.Plan.Layers), rawPlan)
	}
	foundSecond := false
	for _, layer := range result.Plan.Layers {
		if strings.Contains(layer.ID, "seg1") {
			foundSecond = true
			if layer.TransitionIn != nil {
				t.Fatalf("map segment must use its camera motion without fly-under transition: %+v", layer.TransitionIn)
			}
		}
	}
	if !foundSecond {
		t.Fatalf("second map segment layers not found: %+v", result.Plan.Layers)
	}
}

// A chain whose segments escape the item window fails closed instead of
// rendering a mistimed video.
// A producer image_chain with five independently selected images must lower
// to five distinct visual segments — each with its own asset and motion — and
// never collapse into one composite image. This is the consumer half of the
// PipelineGen 5-images -> 5-motions golden.
func TestCompileFiveImageChainKeepsFiveDistinctVisualSegments(t *testing.T) {
	motions := []string{
		"image_focus_reveal",
		"image_roll_depth_in",
		"image_photo_drop",
		"image_spotlight_focus",
		"image_parallax_frame",
	}
	segments := make([]map[string]any, 0, len(motions))
	containerRefs := make([]map[string]any, 0, len(motions))
	for i, motion := range motions {
		ref := map[string]any{
			"asset_id":   fmt.Sprintf("img-%d", i),
			"sha256":     strings.Repeat(fmt.Sprintf("%x", i+1), 64),
			"url":        fmt.Sprintf("https://example.test/img-%d.jpg", i),
			"media_type": "image/jpeg",
		}
		containerRefs = append(containerRefs, ref)
		segments = append(segments, map[string]any{
			"text": "", "motion_id": motion, "preset_id": "image_scale_in",
			"template_id": "IMAGE_OVERLAY", "kind": "image",
			"start_us": i * 3_000_000, "duration_us": 2_800_000,
			"assets": []map[string]any{{
				"asset_id":   fmt.Sprintf("img-%d", i),
				"sha256":     strings.Repeat(fmt.Sprintf("%x", i+1), 64),
				"url":        fmt.Sprintf("https://example.test/img-%d.jpg", i),
				"media_type": "image/jpeg",
			}},
		})
	}
	plan := map[string]any{
		"schema_version": "renderinggen.overlay-plan.v1", "plan_id": "five-images", "video_id": "v",
		"width": 1280, "height": 720, "fps_num": 24, "fps_den": 1,
		"items": []any{map[string]any{
			"id": "five-images:chain-image:0", "kind": "image_chain", "template_id": "IMAGE_CHAIN",
			"start_ms": 0, "end_ms": 15_200,
			"asset_refs": containerRefs,
			"params": map[string]any{
				"chain_camera": "fly_under_fade", "chain_count": 5,
				"chain_segments": segments,
			},
		}},
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic five-image chain: %v", err)
	}
	assetsBySegment := map[int]string{}
	layersBySegment := map[int]int{}
	for _, layer := range result.Plan.Layers {
		if layer.Type != "image" {
			continue
		}
		segment := -1
		for i := 0; i < len(motions); i++ {
			if strings.Contains(layer.ID, fmt.Sprintf(":seg%d", i)) {
				segment = i
				break
			}
		}
		if segment < 0 {
			continue
		}
		layersBySegment[segment]++
		if layer.Asset == "" {
			t.Fatalf("segment %d image layer has no asset path: %+v", segment, layer)
		}
		if previous, ok := assetsBySegment[segment]; ok && previous != layer.Asset {
			t.Fatalf("segment %d produced multiple conflicting assets: %q vs %q", segment, previous, layer.Asset)
		}
		assetsBySegment[segment] = layer.Asset
	}
	if len(assetsBySegment) != 5 {
		t.Fatalf("five-image chain produced %d visual segments, want 5: %+v", len(assetsBySegment), assetsBySegment)
	}
	seenAssets := map[string]bool{}
	for i := 0; i < 5; i++ {
		if layersBySegment[i] == 0 {
			t.Fatalf("segment %d produced no image layer (all layers: %+v)", i, result.Plan.Layers)
		}
		if seenAssets[assetsBySegment[i]] {
			t.Fatalf("segment %d reuses another segment's asset %q; a composite was produced", i, assetsBySegment[i])
		}
		seenAssets[assetsBySegment[i]] = true
	}
}

func TestCompilePhraseChainRejectsEscapingSegment(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-bad","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-1","kind":"phrase_chain","template_id":"PHRASE_CHAIN","preset_id":"phrase_default",
		"motion_id":"phrase_apple_clean_01_blur_soft_reveal","text":"FIRST",
		"start_ms":0,"end_ms":2000,
		"params":{"chain_segments":[
			{"text":"FIRST","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","start_us":0,"duration_us":2000000},
			{"text":"LATE","motion_id":"soft_edge_spotlight_dissolve","preset_id":"phrase_default","start_us":5000000,"duration_us":2000000}
		]}
	}]}`)
	if _, err := CompileSemantic(raw); err == nil {
		t.Fatal("escaping chain segment must fail closed")
	}
}

// A mixed_chain whose FIRST segment is text carries the text runtime
// overrides at chain level (the producer mirrors the first segment). The
// non-text siblings must not inherit them: live failure was
// `cannot apply text runtime override "font_size_px" to a non-text layer`
// on a text-first mixed chain.
func TestCompileMixedChainTextFirstDropsOverridesOnImage(t *testing.T) {
	raw := []byte(`{"schema_version":"renderinggen.overlay-plan.v1","plan_id":"chain-mixed-text-first","video_id":"v","width":1280,"height":720,"fps_num":24,"fps_den":1,"items":[{
		"id":"chain-mixed-tf-1","kind":"mixed_chain","template_id":"MIXED_CHAIN","preset_id":"phrase_default",
		"motion_id":"phrase_apple_clean_01_blur_soft_reveal","text":"presunzione di innocenza",
		"start_ms":10000,"end_ms":16000,
		"asset_refs":[{"asset_id":"img-1","url":"https://example/img.jpg","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","media_type":"image/jpeg"}],
		"params":{"chain_camera":"fly_under_fade","chain_count":2,"font_size_px":82,"glow_size":10,"stroke_size":2,"chain_segments":[
			{"text":"presunzione di innocenza","motion_id":"phrase_apple_clean_01_blur_soft_reveal","preset_id":"phrase_default","template_id":"IMPORTANT_PHRASE","kind":"text_phrase","start_us":10000000,"duration_us":3000000},
			{"text":"","motion_id":"image_focus_reveal","preset_id":"image_scale_in","template_id":"IMAGE_OVERLAY","kind":"image","start_us":13000000,"duration_us":3000000,"asset_id":"img-1"}
		]}
	}]}`)
	result, err := CompileSemantic(raw)
	if err != nil {
		t.Fatalf("CompileSemantic text-first mixed chain: %v", err)
	}
	hasImage, hasText := false, false
	for i := range result.Plan.Layers {
		l := result.Plan.Layers[i]
		if l.Type == "image" {
			hasImage = true
		}
		if strings.Join(strings.Fields(l.Text), " ") == "presunzione di innocenza" {
			hasText = true
		}
	}
	if !hasImage || !hasText {
		rawPlan, _ := json.Marshal(result.Plan)
		t.Fatalf("text-first mixed chain needs image+text, got %s", rawPlan)
	}
}
