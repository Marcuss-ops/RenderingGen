package overlay

import (
	"testing"

	"github.com/Marcuss-ops/RenderingGen/renderinggen/internal/media"
)

// TestCanonicalProfileColorSpaceFollowsTheMediaRegistry is the anti-divergence
// guard for RG-AUD-01: the compile path must not own a second profile
// vocabulary. Every registered profile is checked against the registry fact it
// declares, so a profile added with a pinned bt709 contract gets rec709
// automatically and a profile that pins nothing cannot inherit a colour from a
// stale list of ids.
func TestCanonicalProfileColorSpaceFollowsTheMediaRegistry(t *testing.T) {
	ids := media.ProfileIDs()
	if len(ids) == 0 {
		t.Fatal("media profile registry is empty")
	}
	for _, id := range ids {
		profile, err := media.ResolveProfile(id)
		if err != nil {
			t.Fatalf("registered profile %q does not resolve: %v", id, err)
		}
		got := canonicalProfileColorSpace(id)
		if want := profile.ChrononColorSpace(); got != want {
			t.Errorf("canonicalProfileColorSpace(%q) = %q, registry says %q", id, got, want)
		}
		switch profile.ColorSpace {
		case "bt709":
			if got != "rec709" {
				t.Errorf("profile %q pins bt709 but the compile path wrote %q", id, got)
			}
		case "":
			if got != "" {
				t.Errorf("profile %q pins no colour but the compile path invented %q", id, got)
			}
		}
	}
}

// TestCanonicalProfileColorSpaceCertifiedProfiles pins the five certification
// profiles from the media constants (not string literals): renaming a constant
// without updating the registry now fails here instead of silently dropping
// the colour declaration from the emitted plan.
func TestCanonicalProfileColorSpaceCertifiedProfiles(t *testing.T) {
	for _, id := range []string{
		media.ProfileVeloxAssemblyReadyV1,
		media.ProfileVeloxAssemblyReadyV2,
		media.ProfileVeloxOverlayVideoOnlyV1,
		media.ProfileVeloxOverlayVideoOnlyV2,
		media.ProfileVeloxOverlayVideoOnlyV3,
	} {
		if got := canonicalProfileColorSpace(id); got != "rec709" {
			t.Errorf("canonicalProfileColorSpace(%q) = %q, want rec709", id, got)
		}
	}
	if got := canonicalProfileColorSpace("NOT_A_REGISTERED_PROFILE"); got != "" {
		t.Errorf("unregistered profile got colour %q, want the empty default", got)
	}
}
