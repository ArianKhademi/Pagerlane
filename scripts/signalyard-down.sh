#!/usr/bin/env bash
# Stops what scripts/signalyard-up.sh started. Signalyard itself is left alone.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUN="$ROOT/.signalyard"
source "$ROOT/scripts/docker-lock.sh"
lock_for_run # released when this script exits
for p in pagerlane synthload; do
  [ -f "$RUN/$p.pid" ] && kill "$(cat "$RUN/$p.pid")" 2>/dev/null && rm -f "$RUN/$p.pid"
done
docker compose -f "$ROOT/deploy/signalyard/compose.yaml" down
