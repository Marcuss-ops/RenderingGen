// semantic_map_presentation_params.go owns the certified presentation-parameter
// contract for map items, extracted from semantic_map.go to keep that file
// under the 800-line architecture limit.
package overlay

import "fmt"

func validateMapPresentationParams(item semanticItem) error {
	params := item.Params
	if params == nil {
		return nil
	}
	if err := validateMapPlaceParam(item, params); err != nil {
		return err
	}
	if err := validateCertifiedMapKeys(item, params); err != nil {
		return err
	}
	if err := validateMapFxParam(item, params); err != nil {
		return err
	}
	if err := validateMapPinTimingParam(item, params); err != nil {
		return err
	}
	return validateMapGroupParam(item, params)
}

func validateMapPlaceParam(item semanticItem, params map[string]any) error {
	raw, present := params["map_place"]
	if !present {
		return nil
	}
	place, ok := raw.(string)
	// isSingleLineVisibleText already rejects a blank place, so a separate
	// TrimSpace check restated one of its clauses.
	if !ok || len(place) > 200 || !isSingleLineVisibleText(place) {
		return fmt.Errorf("overlay: map item %q map_place must be non-blank single-line text of at most 200 bytes", item.ID)
	}
	return nil
}

func validateCertifiedMapKeys(item semanticItem, params map[string]any) error {
	for _, certifiedKey := range certifiedMapPresentationKeys {
		raw, present := params[certifiedKey.key]
		if !present {
			continue
		}
		// The certified sets hold catalog ids, and mapcatalog.Load rejects a blank
		// id, so membership already rejects "": an explicit emptiness test could
		// never be the deciding clause.
		if value, ok := raw.(string); !ok || !certifiedKey.certified[value] {
			return fmt.Errorf("overlay: map item %q declares unsupported %s %v", item.ID, certifiedKey.key, raw)
		}
	}
	return nil
}

func validateMapFxParam(item semanticItem, params map[string]any) error {
	raw, present := params["map_fx"]
	if !present {
		return nil
	}
	fx, _ := raw.(string)
	if _, also := params["map_animation"]; also {
		return fmt.Errorf("overlay: map item %q declares both map_fx and map_animation; choose one map treatment", item.ID)
	}
	if item.Map.CameraMove != nil {
		return fmt.Errorf("overlay: map item %q map_fx %q requires a static map (camera_move is not supported)", item.ID, fx)
	}
	pins := len(item.Map.Pins)
	if fx == "city_network_expansion" {
		if pins < 2 || pins > 8 {
			return fmt.Errorf("overlay: map item %q map_fx %q requires 2..8 pins, got %d", item.ID, fx, pins)
		}
		return nil
	}
	if pins != 1 {
		return fmt.Errorf("overlay: map item %q map_fx %q requires exactly one pin, got %d", item.ID, fx, pins)
	}
	return nil
}

func validateMapPinTimingParam(item semanticItem, params map[string]any) error {
	raw, present := params["map_pin_timing"]
	if !present {
		return nil
	}
	pinIDs := make(map[string]bool, len(item.Map.Pins))
	for _, pin := range item.Map.Pins {
		pinIDs[pin.ID] = true
	}
	timing, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("overlay: map item %q map_pin_timing must be an object keyed by pin id", item.ID)
	}
	for pinID, rawEntry := range timing {
		if err := validateMapPinTimingEntry(item, pinIDs, pinID, rawEntry); err != nil {
			return err
		}
	}
	return nil
}

func validateMapPinTimingEntry(item semanticItem, pinIDs map[string]bool, pinID string, rawEntry any) error {
	if !pinIDs[pinID] {
		return fmt.Errorf("overlay: map item %q map_pin_timing references undeclared pin %q", item.ID, pinID)
	}
	entry, ok := rawEntry.(map[string]any)
	if !ok {
		return fmt.Errorf("overlay: map item %q map_pin_timing[%q] must be an object", item.ID, pinID)
	}
	startUS, startOK := mapParamNumber(entry, "start_us")
	durationUS, durationOK := mapParamNumber(entry, "duration_us")
	if !startOK || !durationOK || startUS < 0 || durationUS <= 0 {
		return fmt.Errorf("overlay: map item %q map_pin_timing[%q] requires start_us >= 0 and duration_us > 0", item.ID, pinID)
	}
	// Same invariant as PipelineGen ValidateMapPinTiming: a pin must end
	// inside its own map window. Overflow-safe, no silent clamping;
	// PipelineGen prevents this, RenderingGen rejects it. When the
	// item carries no duration (legacy millisecond path unset),
	// there is no window to enforce — skip rather than rejecting
	// a well-formed pin schedule.
	//
	// One comparison, not three. start_us >= 0 and duration_us > 0 are
	// enforced immediately above, so `start_us > map` and
	// `duration_us > map` are both IMPLIED by `start_us+duration_us >
	// map`; the three-way disjunction could never reject a pin the
	// single sum check accepts.
	mapStartUS, mapEndUS := itemWindowUS(item)
	mapDurationUS := mapEndUS - mapStartUS
	if mapDurationUS > 0 && startUS+durationUS > float64(mapDurationUS) {
		return fmt.Errorf("overlay: map item %q map_pin_timing[%q] escapes the map window: start_us=%v duration_us=%v map_duration_us=%d", item.ID, pinID, startUS, durationUS, mapDurationUS)
	}
	return nil
}

func validateMapGroupParam(item semanticItem, params map[string]any) error {
	raw, present := params["map_group"]
	if !present {
		return nil
	}
	group, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("overlay: map item %q map_group must be an object", item.ID)
	}
	index, indexOK := mapParamNumber(group, "index")
	count, countOK := mapParamNumber(group, "count")
	size, sizeOK := mapParamNumber(group, "size")
	// 1 <= index <= count already implies count >= 1: when index >= 1 a
	// count below 1 fails index > count, and when index < 1 the earlier
	// clause reports this same error.
	if !indexOK || !countOK || !sizeOK || index < 1 || index > count || size < 1 {
		return fmt.Errorf("overlay: map item %q map_group requires 1 <= index <= count and size >= 1", item.ID)
	}
	return nil
}

func mapParamNumber(entry map[string]any, key string) (float64, bool) {
	value, ok := entry[key].(float64)
	return value, ok
}
