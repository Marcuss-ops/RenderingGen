# RG-LAT-01 — decode-mode crossover, captured run 2026-12-07

Host: 24 vCPU, load average 9.46 13.52 20.30, ffmpeg 7.0.2-static.
Source: testdata/golden/Pale-Olive.mp4 (1920x1080, 30 fps, h264), re-encoded to
1080p30 h264, `-g 60 -crf 20` at each duration so the clips are realistic
render outputs.
Command: `DURATIONS="9 10 11 12 13 14 16 20" decode-mode-benchmark.sh <src> 9`
Runs alternate full/sampled so load drift cannot favour one side.

| clip | complete decode (1 process) | sampled (3 processes) | winner |
|---|---|---|---|
|  9 s |  727 ms (min 681, max 838) | 853 ms (min 808, max 1089) | full  -15% |
| 10 s |  756 ms (min 722, max 854) | 850 ms (min 830, max 1021) | full  -11% |
| 11 s |  626 ms (min 474, max 807) | 749 ms (min 579, max 884) | full  -16% |
| 12 s |  871 ms (min 750, max 995) | 913 ms (min 816, max 1011) | full   -5% |
| 13 s |  906 ms (min 824, max 1045) | 928 ms (min 831, max 1111) | full   -2% (inside noise) |
| 14 s |  925 ms (min 650, max 1093) | 883 ms (min 695, max 1070) | sample +5% (inside noise) |
| 16 s | 1103 ms (min 1000, max 1259) | 912 ms (min 828, max 1134) | sample -17% |
| 20 s | 1180 ms (min 981, max 1375) | 856 ms (min 746, max 936) | sample -27% |
| 60 s | 2862 ms (5 runs, min 2806, max 3011) | 1189 ms (min 1132, max 1231) | sample -58% |

A first independent round (5 runs, load 10.95) measured the same sign with the
same shape: 9 s 734 vs 818 ms (full -10%), 20 s 1136 vs 950 ms (sample -16%),
60 s 2862 vs 1189 ms (sample -58%).

## Reading

- The sign is stable below 12 s (full wins by 11-16%) and from 16 s up (sample
  wins by 17-27%, and by 58% at 60 s).
- 13-14 s is the crossover band: the medians cross inside the run-to-run spread
  (13 s: full max 1045 vs sampled min 831), so no threshold can be justified
  from those two points.
- `media.FullDecodeMaxDuration = 10 s` sits two seconds below the ambiguous
  band. The error is not symmetric: at 10 s the sample is 11% slower, at 14 s a
  wrongly-chosen complete decode is 5% slower, and the complete decode is the
  stronger verdict — so the margin errs toward the complete decode.
- On this host and this ffmpeg build the gain of the decision is ~85-125 ms per
  short artifact. The ticket's premise (3.1-4.0 s for the sample against
  1.6-2.2 s for the complete decode, a 2x ratio) did NOT reproduce here: the
  static build starts cheaply enough that the three passes cost about one
  complete decode. The direction reproduced, the magnitude did not. Re-run this
  script on the worker image before quoting a saving in production.
