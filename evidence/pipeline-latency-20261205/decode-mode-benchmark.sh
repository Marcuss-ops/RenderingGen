#!/usr/bin/env bash
# RG-LAT-01 — crossover benchmark: complete decode vs the three sampled passes.
#
# The decode gate's mode follows the artifact's duration (media.DecodeModeFor).
# This script is the measurement behind media.FullDecodeMaxDuration: it builds
# 1080p30 h264 clips of the given durations from one source and times, on the
# SAME file, the two gates the sample tier can run:
#
#   full      ffmpeg -i clip -f null -                  (one process)
#   sampled   -skip_frame nokey; -t 0.5; -sseof -0.5    (three processes)
#
# Runs alternate full/sampled so a load drift on the host does not favour one
# side, and the median of each series is reported.
#
# Usage: decode-mode-benchmark.sh SOURCE.mp4 [RUNS]
#        DURATIONS="9 20 60" decode-mode-benchmark.sh SOURCE.mp4 9
#
# Reproduce the numbers in the ticket on the worker image, not on a busy
# developer host: the 2026-12-07 run was taken at load average 9-20 on 24 vCPU
# and the 13-14 s band still moved inside the run-to-run spread.
set -euo pipefail

SRC=${1:?usage: decode-mode-benchmark.sh SOURCE.mp4 [RUNS]}
RUNS=${2:-9}
DURATIONS=${DURATIONS:-"9 10 11 12 13 14 16 20 60"}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

now_ms() { date +%s%N | awk '{printf "%.0f", $1/1000000}'; }
full() { ffmpeg -nostdin -v error -xerror -i "$1" -f null - 2>/dev/null; }
sampled() {
	ffmpeg -nostdin -v error -xerror -skip_frame nokey -i "$1" -f null - 2>/dev/null || return 1
	ffmpeg -nostdin -v error -xerror -i "$1" -t 0.5 -f null - 2>/dev/null || return 1
	ffmpeg -nostdin -v error -xerror -sseof -0.5 -i "$1" -f null - 2>/dev/null || return 1
}
stats() { sort -n | awk '{a[NR]=$1} END{m=(NR%2? a[(NR+1)/2] : (a[NR/2]+a[NR/2+1])/2); printf "%6.0f (min %d max %d)", m, a[1], a[NR]}'; }

echo "source: $SRC"
echo "ffmpeg: $(ffmpeg -version | head -1)"
echo "load:   $(cut -d' ' -f1-3 /proc/loadavg)   cpus: $(nproc)   runs: $RUNS"
printf "%-8s %-24s %-24s\n" clip "full_ms" "sampled_ms"

for d in $DURATIONS; do
	clip="$work/clip_${d}s.mp4"
	ffmpeg -y -v error -stream_loop -1 -i "$SRC" -t "$d" -an \
		-c:v libx264 -preset veryfast -crf 20 -g 60 -pix_fmt yuv420p "$clip"
	ff=() ss=()
	for i in $(seq 1 "$RUNS"); do
		if [ $((i % 2)) -eq 1 ]; then
			t0=$(now_ms); full "$clip"; t1=$(now_ms); ff+=($((t1-t0)))
			t0=$(now_ms); sampled "$clip"; t1=$(now_ms); ss+=($((t1-t0)))
		else
			t0=$(now_ms); sampled "$clip"; t1=$(now_ms); ss+=($((t1-t0)))
			t0=$(now_ms); full "$clip"; t1=$(now_ms); ff+=($((t1-t0)))
		fi
	done
	printf "%-8s %-24s %-24s\n" "${d}s" \
		"$(printf '%s\n' "${ff[@]}" | stats)" \
		"$(printf '%s\n' "${ss[@]}" | stats)"
done
