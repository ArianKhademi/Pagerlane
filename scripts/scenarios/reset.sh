#!/usr/bin/env bash
# Reset between study sessions:
#   1. turn every feature flag back to "off";
#   2. resolve every open Pagerlane incident (so the next session's alert
#      opens a fresh incident rather than reusing the previous one);
#   3. wait until no Pagerlane-relevant alert is firing.
# The demo is not restarted, so baselines stay warm.
source "$(dirname "$0")/../lib.sh"
lock_ensure # the environment's up script holds the lock
need curl; need python3

all_flags_off

ids="$(curl -fsS "$PAGERLANE_URL/api/incidents" | python3 -c '
import json, sys
print(" ".join(str(i["id"]) for i in json.load(sys.stdin) if i["status"] != "resolved"))')"
for id in $ids; do
  curl -fsS -X POST -H 'Content-Type: application/json' -H 'X-Pagerlane-User: study-facilitator' \
    -d '{"phase":"review"}' "$PAGERLANE_URL/api/incidents/$id/phase" >/dev/null \
    && echo "resolved incident $id"
done

wait_s="${RESET_WAIT_S:-600}"
echo "waiting up to ${wait_s}s for alerts to clear..."
for ((t = 0; t < wait_s; t += 15)); do
  n="$(curl -fsS "$PAGERLANE_URL/api/alerts" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))')"
  if [ "$n" = "0" ]; then echo "clear: no firing alerts"; exit 0; fi
  sleep 15
done
echo "warning: $n alert(s) still firing after ${wait_s}s; check Alertmanager before the next session" >&2
exit 1
