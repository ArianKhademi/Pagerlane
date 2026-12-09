#!/usr/bin/env bash
# Stops what scripts/rigforge-up.sh started. Rigforge's own stack is left
# as it is; it belongs to the Rigforge repo.
set -uo pipefail
RUN="$(cd "$(dirname "$0")/.." && pwd)/.rigforge"
for p in trickle pagerlane; do
  [ -f "$RUN/$p.pid" ] && kill "$(cat "$RUN/$p.pid")" 2>/dev/null && echo "stopped $p"
  rm -f "$RUN/$p.pid"
done
