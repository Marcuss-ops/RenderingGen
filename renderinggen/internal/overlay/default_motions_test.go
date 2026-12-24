package overlay

import (
	"sort"
	"testing"
)

func TestDefaultMotionPoolsAreCatalogProjections(t *testing.T) {
	wantAdmission := map[string]string{
		"image":          "",
		"caption":        TargetCaption,
		"entity_caption": "",
	}
	for _, src := range defaultMotionSources {
		pool := defaultMotionPools[src.name]
		if len(pool) == 0 {
			t.Fatalf("pool %s is empty", src.name)
		}
		if !sort.StringsAreSorted(pool) {
			t.Fatalf("pool %s is not sorted", src.name)
		}
		seen := map[string]bool{}
		for _, id := range pool {
			if seen[id] {
				t.Fatalf("pool %s contains duplicate %q", src.name, id)
			}
			seen[id] = true
			if _, err := resolveMotionDefinition(id); err != nil {
				t.Fatalf("pool %s contains unregistered motion %q: %v", src.name, id, err)
			}
			if want := wantAdmission[src.name]; want != "" && !motionAdmitsTarget(id, want) {
				t.Fatalf("pool %s contains %q which does not admit target %s", src.name, id, want)
			}
			if src.dropRetired {
				if _, retired := retiredEntityCaptionMotions[id]; retired {
					t.Fatalf("pool %s contains retired motion %q", src.name, id)
				}
			}
		}
	}
}
