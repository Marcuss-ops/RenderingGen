#!/usr/bin/env python3
"""Repository-local check for RenderingGen worker GPU lane profile contracts.

The profile files own the absolute lane counts: a deployment change edits the
YAML, not a second copy in this script. This check verifies the invariants the
profiles must satisfy and that files serving the same worker role agree.
"""

from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[1]
# Native worker A and the shared single-daemon profile serve the same role and
# must agree. Worker B is its own daemon/socket and owns a different value.
PROFILE_GROUPS = {
    "native": [ROOT / "infra/native/renderinggen-native.yaml", ROOT / "infra/native/renderinggen-single.yaml", ROOT / "renderinggen/config.yaml"],
    "native-b": [ROOT / "infra/native/renderinggen-b.yaml"],
    "docker": [ROOT / "infra/docker/worker-config.yaml", ROOT / "infra/docker/worker-config-b.yaml", ROOT / "infra/docker/worker-config-drive.yaml"],
    "ci": [ROOT / "infra/docker/worker-config-ci.yaml"],
}


def value_for(path: Path, key: str) -> int:
    text = path.read_text()
    matches = list(re.finditer(rf"(?m)^\s*{re.escape(key)}:\s*(\d+)\s*(?:#.*)?$", text))
    if len(matches) != 1:
        raise ValueError(f"{path.relative_to(ROOT)}: expected exactly one integer {key}, found {len(matches)}")
    return int(matches[0].group(1))


def main() -> int:
    failures = []
    for group, paths in PROFILE_GROUPS.items():
        observed = []
        for path in paths:
            try:
                lanes = value_for(path, "gpu_lanes")
                workers = value_for(path, "pipeline_workers")
            except (OSError, ValueError) as exc:
                failures.append(str(exc))
                continue
            observed.append((path, lanes))
            if lanes < 1:
                failures.append(f"{path.relative_to(ROOT)}: gpu_lanes must be positive, got {lanes}")
            if workers <= 0:
                failures.append(f"{path.relative_to(ROOT)}: pipeline_workers must be positive, got {workers}")
            print(f"{group}: {path.relative_to(ROOT)} pipeline_workers={workers} gpu_lanes={lanes}")
        if len(observed) > 1:
            reference_path, reference_lanes = observed[0]
            for path, lanes in observed[1:]:
                if lanes != reference_lanes:
                    failures.append(
                        f"{path.relative_to(ROOT)}: gpu_lanes={lanes} disagrees with "
                        f"{reference_path.relative_to(ROOT)} gpu_lanes={reference_lanes} for the {group} role"
                    )
    # The producer's gate is deployed separately (systemd drop-in), not
    # represented by a RenderingGen profile file. It is intentionally not
    # conflated with gpu_lanes here; deployment wiring is verified by the
    # operator's live-contract audit.
    if failures:
        print("GPU profile contract FAILED:", file=sys.stderr)
        print("\n".join(f" - {line}" for line in failures), file=sys.stderr)
        return 1
    print("GPU profile contract OK: each role is internally consistent; the absolute lane counts are owned by the profiles")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
