#!/usr/bin/env bash
# Pagerlane on Rigforge. Needs Rigforge's docker compose stack with its
# observability overlay (in the Rigforge repo: make obs-up; or, if it was
# created before, `docker start` its containers). Checks that Prometheus,
# Alertmanager, Tempo and Loki answer, starts a trickle of jobs (one a
# minute, so there is a baseline) and Pagerlane on :8089 with
# deploy/pagerlane.rigforge.yaml. Stop with scripts/rigforge-down.sh.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
RUN="$ROOT/.rigforge"
mkdir -p "$RUN"
source "$ROOT/scripts/docker-lock.sh"
lock_hold # kept until scripts/rigforge-down.sh (the trickle loads Rigforge)
PORT=8089 # listen: in deploy/pagerlane.rigforge.yaml

for u in http://localhost:9090/-/ready http://localhost:9093/-/ready http://localhost:3200/ready http://localhost:3100/ready http://localhost:8081/; do
  curl -fsS -o /dev/null "$u" || { echo "not answering: $u (start Rigforge's stack first)" >&2; exit 1; }
done

(cd "$ROOT/backend" && go build -o "$RUN/pagerlane" ./cmd/pagerlane)
[ -d "$ROOT/frontend/dist" ] || (cd "$ROOT/frontend" && npm ci && npm run build)

nohup python3 "$ROOT/scripts/scenarios/rigforge.py" trickle "${TRICKLE_S:-60}" >"$RUN/trickle.log" 2>&1 &
echo $! >"$RUN/trickle.pid"
PAGERLANE_ACTION_SECRET="${PAGERLANE_ACTION_SECRET:-$(openssl rand -hex 16)}" \
  nohup "$RUN/pagerlane" -config "$ROOT/deploy/pagerlane.rigforge.yaml" -store "${PAGERLANE_STORE:-memory}" \
  -static "$ROOT/frontend/dist" >"$RUN/pagerlane.log" 2>&1 &
echo $! >"$RUN/pagerlane.pid"
for _ in $(seq 1 30); do curl -fs -o /dev/null "http://localhost:$PORT/readyz" && break; sleep 1; done
echo "Pagerlane on http://localhost:$PORT (Rigforge). Jobs trickle in once a minute; give it 10 minutes of baseline."
