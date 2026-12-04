package motion

import "testing"

// TestValidateDefinitionCharacterization pins the EXACT first error every
// definition rule produces. It was written before ValidateDefinition was split
// into named validators, so the split cannot silently reword a message an
// operator (or a catalog authoring test) matches on.
func TestValidateDefinitionCharacterization(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }

	tests := []struct {
		name    string
		motion  MotionDefinition
		wantErr string
	}{
		{
			name:    "missing id",
			motion:  MotionDefinition{},
			wantErr: "motion: definition has no id",
		},
		{
			name:    "deprecation metadata missing",
			motion:  MotionDefinition{ID: "x", Deprecated: true},
			wantErr: `motion "x": deprecated definitions require remove_after and deprecation_note`,
		},
		{
			name:    "map metadata outside its family",
			motion:  MotionDefinition{ID: "x", MapRenderer: "dark_map"},
			wantErr: `motion "x": map renderer metadata requires the map_image_v1/map_view family`,
		},
		{
			name:    "map metadata incomplete",
			motion:  MotionDefinition{ID: "x", Category: "map_image_v1", Targets: []string{"map_view"}, MapRenderer: "dark_map", MapAnimation: "grow"},
			wantErr: `motion "x": map renderer metadata is incomplete or unsupported`,
		},
		{
			name: "map duration is not the fixed pairing",
			motion: MotionDefinition{ID: "x", Category: "map_image_v1", Targets: []string{"map_view"},
				MapRenderer: "dark_map", MapID: "Italy", MapAnimation: "grow",
				DurationBounds: &DurationBounds{MinimumFrames: 120, MaximumFrames: 120}},
			wantErr: `motion "x": paired map motions must have a fixed 150-frame duration`,
		},
		{
			name: "map id has no bundled flag",
			motion: MotionDefinition{ID: "x", Category: "map_image_v1", Targets: []string{"map_view"},
				MapRenderer: "dark_map", MapID: "not-a-country", MapAnimation: "grow",
				DurationBounds: &DurationBounds{MinimumFrames: 150, MaximumFrames: 150}},
			wantErr: `motion "x": map_id "not-a-country" has no bundled country flag`,
		},
		{
			name:    "web metadata missing",
			motion:  MotionDefinition{ID: "x", Category: "web"},
			wantErr: `motion "x": web catalog metadata must declare render_safe, requires_3d and requires_camera`,
		},
		{
			name: "web duration bounds invalid",
			motion: MotionDefinition{ID: "x", Category: "web", RenderSafe: boolPtr(true),
				Requires3D: boolPtr(false), RequiresCamera: boolPtr(false),
				DurationBounds: &DurationBounds{MinimumFrames: 0, MaximumFrames: 5}},
			wantErr: `motion "x": web duration_bounds are invalid`,
		},
		{
			name: "web required property has no track",
			motion: MotionDefinition{ID: "x", Category: "web", RenderSafe: boolPtr(true),
				Requires3D: boolPtr(false), RequiresCamera: boolPtr(false),
				DurationBounds:     &DurationBounds{MinimumFrames: 1, MaximumFrames: 5},
				Tracks:             []TrackDefinition{{Property: "opacity"}},
				RequiredProperties: []string{"scale"}},
			wantErr: `motion "x": required property "scale" has no layer track`,
		},
		{
			name: "web 3D metadata disagrees with its tracks",
			motion: MotionDefinition{ID: "x", Category: "web", RenderSafe: boolPtr(true),
				Requires3D: boolPtr(true), RequiresCamera: boolPtr(true),
				DurationBounds: &DurationBounds{MinimumFrames: 1, MaximumFrames: 5},
				Tracks:         []TrackDefinition{{Property: "opacity"}},
				Targets:        []string{"card"}, SupportedContent: []string{"entity"}},
			wantErr: `motion "x": 3D/camera metadata does not match its camera-backed properties`,
		},
		{
			name: "web catalog incomplete",
			motion: MotionDefinition{ID: "x", Category: "web", RenderSafe: boolPtr(true),
				Requires3D: boolPtr(false), RequiresCamera: boolPtr(false),
				DurationBounds: &DurationBounds{MinimumFrames: 1, MaximumFrames: 5}},
			wantErr: `motion "x": web catalog metadata is incomplete`,
		},
		{
			name:    "track has no keyframes",
			motion:  MotionDefinition{ID: "x", Tracks: []TrackDefinition{{Property: "opacity"}}},
			wantErr: `motion "x": track requires a property and at least two keyframes`,
		},
		{
			name: "track does not start at frame zero",
			motion: MotionDefinition{ID: "x", Tracks: []TrackDefinition{{Property: "opacity",
				Keyframes: []AnimationKeyframe{{Frame: 2, Value: 1.0}, {Frame: 3, Value: 1.0}}}}},
			wantErr: `motion "x": track must start at frame 0, got 2`,
		},
		{
			name:    "text animator has no properties",
			motion:  MotionDefinition{ID: "x", TextAnimators: []TextAnimatorDefinition{{ID: "a"}}},
			wantErr: `motion "x": text animator "a" has no properties`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDefinition(tc.motion)
			if err == nil {
				t.Fatalf("ValidateDefinition accepted an invalid definition")
			}
			if err.Error() != tc.wantErr {
				t.Fatalf("error = %q, want %q", err.Error(), tc.wantErr)
			}
		})
	}

	if err := ValidateDefinition(MotionDefinition{ID: "minimal"}); err != nil {
		t.Fatalf("minimal definition rejected: %v", err)
	}
}
