package overlay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPhraseScenarioPlansCompileInRenderingGen is the RenderingGen half of the
// PHRASEMOT-10 offline E2E scenarios. The plans are sealed by the real
// BrainRust compiler in the sibling PipelineGen tree; this test certifies that
// every phrase and its selected motion lowers to a text layer. It is
// workspace-gated (a standalone RenderingGen checkout skips it) because the
// producer owns the fixtures.
func TestPhraseScenarioPlansCompileInRenderingGen(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(repoRoot)
	fixtureDir := filepath.Join(workspace, "refactored", "internal", "capabilities", "scripts",
		"testdata", "overlay_plan", "map_plan")

	for _, name := range []string{"rick_ross_scenario", "economy_scenario"} {
		name := name
		t.Run(name, func(t *testing.T) {
			planPath := filepath.Join(fixtureDir, name+".plan.json")
			raw, err := os.ReadFile(planPath)
			if os.IsNotExist(err) {
				t.Skipf("%s is not available in this workspace checkout", planPath)
			}
			if err != nil {
				t.Fatalf("read %s: %v", planPath, err)
			}

			var plan struct {
				Items []struct {
					Kind     string `json:"kind"`
					Template string `json:"template_id"`
					Text     string `json:"text"`
					MotionID string `json:"motion_id"`
				} `json:"items"`
			}
			if err := json.Unmarshal(raw, &plan); err != nil {
				t.Fatalf("decode %s: %v", planPath, err)
			}
			var phrases int
			for _, item := range plan.Items {
				if item.Kind == "text_phrase" && item.Template == "IMPORTANT_PHRASE" {
					phrases++
					if strings.TrimSpace(item.Text) == "" || strings.TrimSpace(item.MotionID) == "" {
						t.Fatalf("scenario phrase %+v has no text or motion", item)
					}
				}
			}
			if phrases == 0 {
				t.Fatalf("%s carries no phrase items", planPath)
			}

			projected, err := projectPipelineGenPlan(raw)
			if err != nil {
				t.Fatalf("project %s: %v", planPath, err)
			}
			result, err := CompileSemantic(projected)
			if err != nil {
				t.Fatalf("compile %s: %v", planPath, err)
			}
			var compiledText strings.Builder
			for _, layer := range result.Plan.Layers {
				if layer.Type == "text" {
					compiledText.WriteString(layer.Text)
					compiledText.WriteByte('\n')
				}
			}
			normalized := strings.Join(strings.Fields(compiledText.String()), " ")
			for _, item := range plan.Items {
				if item.Kind != "text_phrase" || item.Template != "IMPORTANT_PHRASE" {
					continue
				}
				want := strings.Join(strings.Fields(item.Text), " ")
				if !strings.Contains(normalized, want) {
					t.Fatalf("compiled text %q does not contain the scenario phrase %q", normalized, want)
				}
			}
		})
	}
}
