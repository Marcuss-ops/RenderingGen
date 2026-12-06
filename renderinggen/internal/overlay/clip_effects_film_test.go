package overlay

import "testing"

func floatPtr(value float64) *float64 { return &value }
func intPtr(value int) *int           { return &value }
func uint32Ptr(value uint32) *uint32  { return &value }

// TestResolveClipEffectsFilmSet proves the public wire names reach Chronon's
// native effect names: a payload field is not dropped on the way to the plan.
func TestResolveClipEffectsFilmSet(t *testing.T) {
	cases := []struct {
		name     string
		effect   semanticClipEffect
		wantType string
		want     map[string]any
	}{
		{
			name:     "film halation",
			effect:   semanticClipEffect{Type: "film_halation", Intensity: floatPtr(0.5), Threshold: floatPtr(0.85), Softness: floatPtr(0.15), Radius: floatPtr(12)},
			wantType: "halation",
			want: map[string]any{
				"intensity": 0.5, "threshold": 0.85, "softness": 0.15, "radius_px": 12.0,
			},
		},
		{
			name:     "radial blur",
			effect:   semanticClipEffect{Type: "radial_blur", Amount: floatPtr(0.6), Size: intPtr(8)},
			wantType: "radial_blur",
			want:     map[string]any{"amount": 0.6, "render_samples": 8},
		},
		{
			name:     "bulge",
			effect:   semanticClipEffect{Type: "bulge", Amount: floatPtr(0.4), Radius: floatPtr(0.5)},
			wantType: "bulge",
			want:     map[string]any{"amount": 0.4, "radius": 0.5},
		},
		{
			name:     "echo",
			effect:   semanticClipEffect{Type: "echo", Amount: floatPtr(0.5), Size: intPtr(3)},
			wantType: "echo",
			want:     map[string]any{"decay": 0.5, "echoes": 3},
		},
		{
			name:     "twirl",
			effect:   semanticClipEffect{Type: "twirl", Angle: floatPtr(90), Radius: floatPtr(0.5)},
			wantType: "twirl",
			want:     map[string]any{"angle_degrees": 90.0, "radius": 0.5},
		},
		{
			name:     "ripple",
			effect:   semanticClipEffect{Type: "ripple", Radius: floatPtr(0.25), Amount: floatPtr(0.05), Speed: floatPtr(1.5)},
			wantType: "ripple",
			want:     map[string]any{"radius": 0.25, "wave_height": 0.05, "wave_speed": 1.5},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := resolveClipEffects([]semanticClipEffect{tc.effect})
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if len(out) != 1 || out[0].Type != tc.wantType {
				t.Fatalf("effects = %+v, want one %q", out, tc.wantType)
			}
			for key, want := range tc.want {
				if got := out[0].Params[key]; got != want {
					t.Fatalf("%s = %v, want %v", key, got, want)
				}
			}
		})
	}
}

// TestResolveClipEffectsRetroTvLowersToNativePrimitives proves the analog-video
// look reaches effects the Vulkan lane executes. Chronon has no stylize.retro_tv
// kernel, so emitting it directly was a silent no-op.
func TestResolveClipEffectsRetroTvLowersToNativePrimitives(t *testing.T) {
	out, err := resolveClipEffects([]semanticClipEffect{{
		Type: "retro_tv", Amount: floatPtr(0.4), Intensity: floatPtr(0.1),
		Radius: floatPtr(8), Size: intPtr(3), Speed: floatPtr(24), Seed: uint32Ptr(7),
	}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	wantTypes := []string{"chromatic_aberration", "noise", "scanlines"}
	if len(out) != len(wantTypes) {
		t.Fatalf("effects = %+v, want %d native stages", out, len(wantTypes))
	}
	for i, want := range wantTypes {
		if out[i].Type != want {
			t.Fatalf("effects[%d].type = %q, want %q", i, out[i].Type, want)
		}
	}
	if got := out[0].Params["red_offset"]; got != 3.2 {
		t.Fatalf("red_offset = %v, want 3.2", got)
	}
	if got := out[1].Params["amount"]; got != 0.1 {
		t.Fatalf("noise amount = %v, want 0.1", got)
	}
	if got := out[2].Params["amount"]; got != 0.2 {
		t.Fatalf("scanline amount = %v, want 0.2", got)
	}
}

// TestResolveClipEffectsAnamorphicStreakLowersToLensFlare pins the native
// substitute: the lens flare streak wing, with halo and ghost disabled so the
// look stays a horizontal highlight smear.
func TestResolveClipEffectsAnamorphicStreakLowersToLensFlare(t *testing.T) {
	out, err := resolveClipEffects([]semanticClipEffect{{
		Type: "anamorphic_streak", Intensity: floatPtr(0.35), Threshold: floatPtr(0.85),
		Softness: floatPtr(0.1), Radius: floatPtr(128),
	}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(out) != 1 || out[0].Type != "catalog" {
		t.Fatalf("effects = %+v, want one catalog effect", out)
	}
	if got := out[0].Params["effect_id"]; got != "light.lens_flare" {
		t.Fatalf("effect_id = %v, want light.lens_flare", got)
	}
}

// TestResolveClipEffectsFilmSetFailsClosed keeps the no-op guard: a film effect
// without its defining parameter is a payload bug, not a silent default.
func TestResolveClipEffectsFilmSetFailsClosed(t *testing.T) {
	cases := []semanticClipEffect{
		{Type: "retro_tv"},
		{Type: "film_halation"},
		{Type: "anamorphic_streak"},
		{Type: "radial_blur"},
		{Type: "bulge"},
		{Type: "echo"},
		{Type: "twirl"},
		{Type: "ripple"},
	}
	for _, effect := range cases {
		if _, err := resolveClipEffects([]semanticClipEffect{effect}); err == nil {
			t.Fatalf("%s without its defining parameter should fail closed", effect.Type)
		}
	}
}
