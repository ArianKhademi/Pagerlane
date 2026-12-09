#!/usr/bin/env bash
# Pagerlane on Signalyard. Needs Signalyard running on kind (in the
# Signalyard repo: make kind-up kind-deploy), which publishes its Collector
# on localhost:24317, Prometheus on 29090 and the query API on 28080.
#
# Starts synthload with -metrics against Signalyard's Collector, the
# alerting pair from deploy/signalyard/compose.yaml, and Pagerlane on :8088
# with deploy/pagerlane.signalyard.yaml (in-memory store).
# Stop everything with scripts/signalyard-down.sh.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUN="$ROOT/.signalyard"
mkdir -p "$RUN"
source "$ROOT/scripts/docker-lock.sh"
lock_hold # kept until scripts/signalyard-down.sh (synthload loads Signalyard's cluster)

curl -fsS -o /dev/null http://localhost:28080/openapi.yaml || { echo "Signalyard's query API is not on localhost:28080" >&2; exit 1; }

(cd "$ROOT/backend" && go build -o "$RUN/synthload" ./cmd/synthload && go build -o "$RUN/pagerlane" ./cmd/pagerlane)
[ -d "$ROOT/frontend/dist" ] || (cd "$ROOT/frontend" && npm ci && npm run build)

nohup "$RUN/synthload" -otlp localhost:24317 -listen :14001 -env signalyard -metrics -rps 4 >"$RUN/synthload.log" 2>&1 &
echo $! >"$RUN/synthload.pid"
docker compose -f "$ROOT/deploy/signalyard/compose.yaml" up -d
PAGERLANE_ACTION_SECRET="${PAGERLANE_ACTION_SECRET:-$(openssl rand -hex 16)}" \
  nohup "$RUN/pagerlane" -config "$ROOT/deploy/pagerlane.signalyard.yaml" -store memory -static "$ROOT/frontend/dist" >"$RUN/pagerlane.log" 2>&1 &
echo $! >"$RUN/pagerlane.pid"
for _ in $(seq 1 30); do curl -fs -o /dev/null http://localhost:8088/readyz && break; sleep 1; done
echo "Pagerlane on http://localhost:8088 (Signalyard). Leave synthload running 10 minutes for a baseline, then:"
echo "  FLAGD_UI_URL=http://localhost:14001 bash -c 'source scripts/lib.sh; set_flag paymentFailure 50%'"
