#!/usr/bin/env bash
set -euo pipefail

# The export reads the queue ledger, so artifact-keys consumes DATABASE_URL
# while the shared PipelineGen environment owns the canonical media PostgreSQL
# DSN under PIPELINEGEN_MEDIA_POSTGRES_DSN. Keep the secret in the
# operator-owned .env; this wrapper only maps the names at process start and
# never copies the value into the repository or a world-readable unit file.
#
# It is the same environment contract as renderinggen-queue-wrapper.sh: the
# queue and its reference export must read the SAME ledger, or the export would
# protect addresses the queue does not own.
env_file="${RENDERINGGEN_ENV_FILE:-/etc/renderinggen/queue.env}"

if [[ ! -r "$env_file" ]]; then
  echo "renderinggen-artifact-keys-wrapper: cannot read the environment file: $env_file" >&2
  echo "set RENDERINGGEN_ENV_FILE (or install the file at the default path)" >&2
  exit 1
fi

set -a
# shellcheck source=/dev/null
. "$env_file"
set +a

: "${PIPELINEGEN_MEDIA_POSTGRES_DSN:?PIPELINEGEN_MEDIA_POSTGRES_DSN is required}"
export DATABASE_URL="${PIPELINEGEN_MEDIA_POSTGRES_DSN}"
exec /usr/local/bin/artifact-keys "$@"
