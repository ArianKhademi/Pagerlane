#!/usr/bin/env bash
# Start the realstack environment: real Prometheus, Alertmanager, Tempo,
# OpenSearch and an OpenTelemetry Collector, plus Postgres; then the
# synthetic workload (backend/cmd/synthload) in the background.
#
#   scripts/realstack-up.sh                 # fault injected after 4 minutes
#   INJECT_AFTER=0 scripts/realstack-up.sh  # never inject
#   REGISTRY=mirror.gcr.io/ scripts/realstack-up.sh   # pull through a mirror
source "$(dirname "$0")/lib.sh"
need docker; need go
lock_hold # kept until scripts/realstack-down.sh
docker compose -f "$ROOT/deploy/realstack/compose.yaml" up -d --wait
mkdir -p "$ROOT/.realstack"
( cd "$ROOT/backend" && go build -o "$ROOT/.realstack/synthload" ./cmd/synthload )
nohup "$ROOT/.realstack/synthload" -inject-after "${INJECT_AFTER:-4m}" > "$ROOT/.realstack/synthload.log" 2>&1 &
echo $! > "$ROOT/.realstack/synthload.pid"
cat <<MSG
realstack is up; synthload pid $(cat "$ROOT/.realstack/synthload.pid"), log .realstack/synthload.log
Run Pagerlane against it:
  cd backend && DATABASE_URL='postgres://pagerlane:pagerlane@localhost:5432/pagerlane?sslmode=disable' \\
    PAGERLANE_ACTION_SECRET=dev go run ./cmd/pagerlane -config ../deploy/pagerlane.realstack.yaml -static ../frontend/dist
Flags: FLAGD_UI_URL=http://localhost:14001 scripts/scenarios/inject.sh S1
MSG
