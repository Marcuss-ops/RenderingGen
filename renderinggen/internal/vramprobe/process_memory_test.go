package vramprobe

import "testing"

func TestClassifyGPUProcess(t *testing.T) {
	tests := []struct{ cmdline, want string }{
		{"/usr/local/bin/chronon3d_cli\x00--daemon", "chronon"},
		{"/usr/bin/ollama\x00serve", "ollama"},
		{"/opt/llama-server --model x", "ollama"},
		{"/srv/.venv-whisper/bin/python3\x00worker", "whisper"},
		{"/usr/bin/python3\x00worker", "other"},
	}
	for _, test := range tests {
		if got := classifyGPUProcess(test.cmdline); got != test.want {
			t.Errorf("classifyGPUProcess(%q) = %q, want %q", test.cmdline, got, test.want)
		}
	}
}

func TestMergeProcessPeaksKeepsMaximumPerPID(t *testing.T) {
	got := mergeProcessPeaks(
		[]ProcessPeak{{Identity: "ollama/pid-7", Kind: "ollama", PID: 7, PeakMiB: 500}},
		[]ProcessPeak{
			{Identity: "ollama/pid-7", Kind: "ollama", PID: 7, PeakMiB: 620},
			{Identity: "whisper/pid-8", Kind: "whisper", PID: 8, PeakMiB: 168},
		},
	)
	if len(got) != 2 || got[0].Identity != "ollama/pid-7" || got[0].PeakMiB != 620 || got[1].PeakMiB != 168 {
		t.Fatalf("merged process peaks = %+v", got)
	}
}
