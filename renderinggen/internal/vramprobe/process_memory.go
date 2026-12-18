package vramprobe

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// gpuProcessMemory attributes NVIDIA's per-process device-memory view without
// retaining command-line arguments. A missing process list is represented by
// an empty slice; device-wide sampling remains authoritative.
func gpuProcessMemory(ctx context.Context) []ProcessPeak {
	out, err := exec.CommandContext(ctx, "nvidia-smi",
		"--query-compute-apps=pid,used_memory", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var peaks []ProcessPeak
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Split(line, ",")
		if len(fields) < 2 {
			continue
		}
		pid, pidErr := strconv.Atoi(strings.TrimSpace(fields[0]))
		memory, memoryErr := strconv.Atoi(strings.TrimSpace(fields[1]))
		if pidErr != nil || memoryErr != nil || pid <= 0 || memory < 0 {
			continue
		}
		cmdline, readErr := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		if readErr != nil {
			continue
		}
		kind := classifyGPUProcess(string(cmdline))
		peaks = append(peaks, ProcessPeak{
			Identity: kind + "/pid-" + strconv.Itoa(pid),
			Kind:     kind,
			PID:      pid,
			PeakMiB:  memory,
		})
	}
	return peaks
}

func classifyGPUProcess(cmdline string) string {
	command := strings.ToLower(strings.ReplaceAll(cmdline, "\x00", " "))
	switch {
	case strings.Contains(command, "chronon3d_cli"):
		return "chronon"
	case strings.Contains(command, "ollama") || strings.Contains(command, "llama-server"):
		return "ollama"
	case strings.Contains(command, "whisper"):
		return "whisper"
	default:
		return "other"
	}
}
