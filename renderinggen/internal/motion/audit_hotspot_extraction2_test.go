package motion

import (
	"strings"
	"testing"
)

func TestImageGroupAndPremiumHelpers(t *testing.T) {
	if err := validateImageGroupV1(MotionDefinition{ID: "m", Category: "image_group_v1"}); err == nil || !strings.Contains(err.Error(), "requires a render-safe group recipe") {
		t.Fatalf("missing metadata: got %v", err)
	}
	if err := validateImageGroupV1(MotionDefinition{ID: "m", Category: "other", GroupRecipe: &GroupMotionRecipe{}}); err == nil || !strings.Contains(err.Error(), "only valid in image_group_v1") {
		t.Fatalf("group recipe outside family: got %v", err)
	}
	component := ImageMotionComponent{ID: "c", Type: "shape", Shape: "rect", Fill: []float64{1, 1, 1, 1}}
	if err := validatePremiumComponentShape("m", component); err != nil {
		t.Fatalf("valid component shape: got %v", err)
	}
	component.Type = "bogus"
	if err := validatePremiumComponentShape("m", component); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("invalid component type: got %v", err)
	}
	if has3D, err := validatePremiumComponentMotion("m", ImageMotionComponent{ID: "c"}); err != nil || has3D {
		t.Fatalf("empty motion: got has3D=%v err=%v", has3D, err)
	}
	if _, err := validatePremiumComponentMotion("m", ImageMotionComponent{ID: "c", Effects: []ImageMotionEffect{{Type: "bogus"}}}); err == nil || !strings.Contains(err.Error(), "unsupported effect type") {
		t.Fatalf("invalid effect: got %v", err)
	}
}
