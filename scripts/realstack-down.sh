#!/usr/bin/env bash
# Stop synthload and the realstack containers (and their data).
source "$(dirname "$0")/lib.sh"
lock_for_run # released when this script exits
if [ -f "$ROOT/.realstack/synthload.pid" ]; then
  kill "$(cat "$ROOT/.realstack/synthload.pid")" 2>/dev/null || true
  rm -f "$ROOT/.realstack/synthload.pid"
fi
docker compose -f "$ROOT/deploy/realstack/compose.yaml" down -v
