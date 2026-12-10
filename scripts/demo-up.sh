#!/usr/bin/env bash
# Start the OpenTelemetry Demo (pinned) with Pagerlane's overlay: Tempo,
# Alertmanager, alert rules, the conventions collector config, Postgres and
# Pagerlane itself. Needs Docker with ~10 GB of memory for the full demo.
#
#   scripts/demo-up.sh            # clone (first run), build Pagerlane, start
#   DEMO_VERSION=3.1.0 scripts/demo-up.sh
source "$(dirname "$0")/lib.sh"
need git; need docker
lock_hold # kept until scripts/demo-down.sh

if [ ! -d "$DEMO_DIR/.git" ]; then
  mkdir -p "$(dirname "$DEMO_DIR")"
  git clone --depth 1 --branch "$DEMO_VERSION" https://github.com/open-telemetry/opentelemetry-demo.git "$DEMO_DIR"
fi
have="$(cd "$DEMO_DIR" && git describe --tags 2>/dev/null || echo unknown)"
if [ "$have" != "$DEMO_VERSION" ]; then
  echo "warning: $DEMO_DIR is at $have, expected $DEMO_VERSION (delete it to re-clone)" >&2
fi

export DEMO_VERSION
demo_compose up -d --build pagerlane
demo_compose up -d
cat <<MSG

Started. Give it 2-3 minutes for every service and the load generator.
  Pagerlane     http://localhost:8088
  Demo shop     http://localhost:8080
  Grafana       http://localhost:8080/grafana/   (study baseline)
  Flags (flagd) http://localhost:8080/feature
  Prometheus    http://localhost:9090   Alertmanager http://localhost:9093

Inject a scenario: scripts/scenarios/inject.sh S1   Reset: scripts/scenarios/reset.sh
MSG
