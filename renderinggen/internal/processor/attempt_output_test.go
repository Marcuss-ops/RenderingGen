package processor

import "testing"

func TestAttemptOutputNameIsGenerationIsolated(t *testing.T) {
	cases := map[int]string{0: "result.mp4", 1: "result.mp4", 2: "result-attempt-2.mp4", 4: "result-attempt-4.mp4"}
	for attempt, want := range cases {
		if got := attemptOutputName(attempt); got != want {
			t.Fatalf("attempt %d = %q, want %q", attempt, got, want)
		}
	}
}
