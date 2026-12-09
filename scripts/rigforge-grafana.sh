#!/usr/bin/env bash
# Rigforge's Grafana image on 127.0.0.1:13000, for machines where port 3000
# is taken (docs/study/README.md, "Port 3000 conflict"). The study baseline
# role is set here, by Pagerlane, not by Rigforge's repo: anonymous Viewer
# with Explore (viewers_can_edit), the same as deploy/demo/compose.pagerlane.yaml
# gives the demo's Grafana.
#
#   scripts/rigforge-grafana.sh up     # needs Rigforge's network (rigforge_default)
#   scripts/rigforge-grafana.sh down   # removes the container
set -euo pipefail
NAME=pagerlane-rigforge-grafana
source "$(dirname "$0")/docker-lock.sh"
case "${1:-up}" in
  up)
    lock_hold # kept until `down`
    docker run -d --name "$NAME" --network rigforge_default \
      -p 127.0.0.1:13000:3000 \
      -e GF_AUTH_ANONYMOUS_ENABLED=true \
      -e GF_AUTH_ANONYMOUS_ORG_ROLE=Viewer \
      -e GF_USERS_VIEWERS_CAN_EDIT=true \
      -e GF_SECURITY_ADMIN_PASSWORD="${GF_SECURITY_ADMIN_PASSWORD:-admin}" \
      -e GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH=/var/lib/grafana/dashboards/overview.json \
      rigforge-grafana
    for _ in $(seq 1 60); do curl -fs -o /dev/null http://127.0.0.1:13000/api/health && break; sleep 1; done
    echo "Rigforge's Grafana on http://localhost:13000 (anonymous Viewer, Explore)"
    ;;
  down)
    lock_for_run
    docker rm -f "$NAME"
    ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
