package editoriallayers

import (
	"strings"
	"testing"
)

// TestVerifiedAssetPredicatesAreTheSingleRule pins the two predicates the
// semantic compiler now shares instead of re-spelling.
//
// The editorial callout gate used `len(SHA256) == 64`, which accepts 64
// characters that are not a digest, and an `image/` prefix test that rejects the
// bare `image` media type this package accepts. A callout could therefore pass
// the compiler gate and fail (or pass) the lowering gate for the same asset.
// These cases are the divergences, written down so a future "simplification"
// back to a length check fails here instead of shipping.
func TestVerifiedAssetPredicatesAreTheSingleRule(t *testing.T) {
	valid := strings.Repeat("a", 64)
	cases := []struct {
		name      string
		asset     *AssetRef
		wantAsset bool
		wantImage bool
	}{
		{name: "nil", asset: nil},
		{name: "empty", asset: &AssetRef{}},
		{name: "no digest", asset: &AssetRef{AssetID: "a", MediaType: "image/png"}},
		{name: "short digest", asset: &AssetRef{AssetID: "a", SHA256: valid[:63], MediaType: "image/png"}},
		{
			name:      "64 non-hex characters",
			asset:     &AssetRef{AssetID: "a", SHA256: strings.Repeat("z", 64), MediaType: "image/png"},
			wantAsset: false,
			wantImage: false,
		},
		{name: "digest but no id", asset: &AssetRef{SHA256: valid, MediaType: "image/png"}},
		{name: "untyped", asset: &AssetRef{AssetID: "a", SHA256: valid}, wantAsset: true},
		{name: "bare image media type", asset: &AssetRef{AssetID: "a", SHA256: valid, MediaType: "image"}, wantAsset: true, wantImage: true},
		{name: "image subtype", asset: &AssetRef{AssetID: "a", SHA256: valid, MediaType: "IMAGE/PNG"}, wantAsset: true, wantImage: true},
		{name: "video", asset: &AssetRef{AssetID: "a", SHA256: valid, MediaType: "video/mp4"}, wantAsset: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifiedAsset(tc.asset); got != tc.wantAsset {
				t.Errorf("VerifiedAsset() = %v, want %v", got, tc.wantAsset)
			}
			if got := VerifiedImageAsset(tc.asset); got != tc.wantImage {
				t.Errorf("VerifiedImageAsset() = %v, want %v", got, tc.wantImage)
			}
		})
	}
}
