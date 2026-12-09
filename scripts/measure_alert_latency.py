#!/usr/bin/env python3
"""Measure flag flip -> alert latency on the demo.

    python3 scripts/measure_alert_latency.py FLAG VARIANT ALERTNAME SERVICE OUT.json

Flips one flag with scripts/lib.sh set_flag, polls Alertmanager
(localhost:9093/api/v2/alerts) every 5 s for up to 10 minutes and records
the flip time, the matching alert's startsAt and when the poll first saw
it, plus every other alert that appeared. Reset with
scripts/scenarios/reset.sh first. Used for docs/measurements.md."""
import datetime as dt
import json
import os
import subprocess
import sys
import time
import urllib.request
if len(sys.argv) != 6:
    sys.exit(__doc__)
flag, variant, alertname, service, out = sys.argv[1:6]
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
def now(): return dt.datetime.now(dt.timezone.utc)
def alerts():
    with urllib.request.urlopen("http://localhost:9093/api/v2/alerts?active=true&silenced=false&inhibited=false", timeout=5) as r:
        return json.load(r)
pre = alerts()
subprocess.run(["bash", "-c", f'source {ROOT}/scripts/lib.sh; set_flag {flag} "{variant}"'], check=True)
flip = now()
print("flip", flip.isoformat(), flush=True)
seen = {}
res = {"flag": flag, "variant": variant, "expected_alert": alertname, "service": service,
       "flip": flip.isoformat(), "alerts_before": [(a["labels"].get("alertname"), a["labels"].get("service_name")) for a in pre]}
deadline = time.time() + 600
match = None
while time.time() < deadline:
    try: cur = alerts()
    except Exception as e: print("poll error", e, flush=True); time.sleep(5); continue
    for a in cur:
        L = a["labels"]; key = (L.get("alertname"), L.get("service_name"), L.get("span_name"))
        if key not in seen:
            seen[key] = {"labels": L, "startsAt": a["startsAt"], "first_seen": now().isoformat()}
            print("new alert", key, a["startsAt"], flush=True)
            if L.get("alertname") == alertname and L.get("service_name") == service and match is None:
                match = seen[key]
    if match: break
    time.sleep(5)
res["all_alerts_seen"] = list(seen.values())
if match:
    st = dt.datetime.fromisoformat(match["startsAt"].replace("Z", "+00:00"))
    fs = dt.datetime.fromisoformat(match["first_seen"])
    res.update(match=match, flip_to_startsAt_s=round((st - flip).total_seconds(), 1), flip_to_first_seen_s=round((fs - flip).total_seconds(), 1))
    print(f"MATCH {alertname} {service}: startsAt +{res['flip_to_startsAt_s']}s, seen +{res['flip_to_first_seen_s']}s", flush=True)
else:
    print("NO MATCH within 600 s", flush=True)
json.dump(res, open(out, "w"), indent=2)
