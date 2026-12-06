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
			name:     "retro tv",
			effect:   semanticClipEffect{Type: "retro_tv", Amount: floatPtr(0.4), Intensity: floatPtr(0.1), Radius: floatPtr(8), Size: intPtr(3), Speed: floatPtr(24), Seed: uint32Ptr(7)},
			wantType: "retro_tv",
			want: map[string]any{
				"bleed_strength": 0.4, "luma_noise": 0.1, "smear_px": 8.0,
				"jitter_px": 3, "jitter_speed": 24.0, "seed": 7,
			},
		},
		{
			name:     "film halation",
			effect:   semanticClipEffect{Type: "film_halation", Intensity: floatPtr(0.5), Threshold: floatPtr(0.85), Softness: floatPtr(0.15), Radius: floatPtr(12)},
			wantType: "halation",
			want: map[string]any{
				"intensity": 0.5, "threshold": 0.85, "softness": 0.15, "radius_px": 12.0,
			},
		},
		{
			name:     "anamorphic streak",
			effect:   semanticClipEffect{Type: "anamorphic_streak", Intensity: floatPtr(0.35), Threshold: floatPtr(0.85), Softness: floatPtr(0.1), Radius: floatPtr(128)},
			wantType: "anamorphic_streak",
			want: map[string]any{
				"intensity": 0.35, "threshold": 0.85, "softness": 0.1, "streak_length_px": 128.0,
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
