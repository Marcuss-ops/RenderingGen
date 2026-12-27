package processor

import "fmt"

// attemptOutputName separates each retry's physical output. A retried job
// reuses its workspace, so a single "result.mp4" let attempt N resume bytes
// written by attempt N-1 (including a truncated file with a stale receipt).
// The first attempt keeps the historical name; later attempts are isolated and
// can only be resumed through resumableRender's receipt/telemetry gate.
func attemptOutputName(attempt int) string {
	if attempt <= 1 {
		return "result.mp4"
	}
	return fmt.Sprintf("result-attempt-%d.mp4", attempt)
}
