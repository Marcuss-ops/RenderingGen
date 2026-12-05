package cli

// render.go owns the render-plan invocation the small developer commands share.
// date-animation and map-tactical-fill carried byte-identical copies of this
// function: the command-level flags stay in each command, the invocation and
// its path resolution do not.
import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// RenderPlan runs `chronon3d_cli render-plan` for a materialized plan. stderr
// receives the renderer progress: with a command's -json flag, stdout must stay
// one machine-readable result.
func RenderPlan(planPath, renderPath, chrononBinary, assetsRoot string, stderr io.Writer) error {
	binary := ResolveChronon(chrononBinary)
	if binary == "" {
		return fmt.Errorf("chronon3d_cli not found; pass -chronon or set CHRONON_BIN")
	}
	root := ResolveAssetsRoot(assetsRoot)
	if root == "" {
		return fmt.Errorf("ChrononTemplate root not found; pass -assets-root or set CHRONON_TEMPLATE_ROOT")
	}
	if dir := filepath.Dir(renderPath); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create render directory: %w", err)
		}
	}
	command := exec.Command(binary, "render-plan",
		"--input", planPath,
		"--output", renderPath,
		"--assets-root", root,
		"--backend", "vulkan",
		"--rate-control", "crf",
		"--crf", "14",
		"--encode-preset", "slow",
	)
	command.Stdout = stderr
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("render failed: %w", err)
	}
	return nil
}
