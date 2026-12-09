#!/usr/bin/env python3
"""Measure fault injection -> alert latency.

    python3 scripts/measure_alert_latency.py --alert ALERTNAME [--service S] \\
        (--flag FLAG VARIANT | --inject 'shell command') --out OUT.json

Injects the fault (a flagd flag flip through scripts/lib.sh set_flag, or any
shell command, such as a scripts/scenarios inject script), polls
Alertmanager every 5 s for up to --timeout seconds (default 600) and records
the injection time, the matching alert's startsAt and when the poll first
saw it, plus every other alert that appeared. Without --service the first
new alert with that name matches (for rules with no service_name label).
Reset the environment first. ALERTMANAGER_URL defaults to
http://localhost:9093; FLAGD_UI_URL is read by scripts/lib.sh.
Used for docs/measurements.md.
"""
import argparse
import datetime as dt
import json
import os
import subprocess
import time
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
AM = os.environ.get("ALERTMANAGER_URL", "http://localhost:9093").rstrip("/")


def now():
    return dt.datetime.now(dt.timezone.utc)


def alerts():
    with urllib.request.urlopen(f"{AM}/api/v2/alerts?active=true&silenced=false&inhibited=false", timeout=5) as r:
        return json.load(r)


def main():
    p = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    p.add_argument("--alert", required=True)
    p.add_argument("--service")
    g = p.add_mutually_exclusive_group(required=True)
    g.add_argument("--flag", nargs=2, metavar=("FLAG", "VARIANT"))
    g.add_argument("--inject", metavar="CMD")
    p.add_argument("--out", required=True)
    p.add_argument("--timeout", type=int, default=600)
    a = p.parse_args()

    pre = alerts()
    before = {(x["labels"].get("alertname"), x["labels"].get("service_name"), x["labels"].get("span_name")) for x in pre}
    if a.flag:
        cmd = f'source {ROOT}/scripts/lib.sh; set_flag {a.flag[0]} "{a.flag[1]}"'
    else:
        cmd = a.inject
    began = now()
    subprocess.run(["bash", "-c", cmd], check=True)
    # For a flag the flip is one HTTP call; for a script, the fault starts
    # when the script returns (it may wait for the fault to take hold).
    flip = now() if a.flag else began
    print("inject", flip.isoformat(), flush=True)
    res = {"inject": a.flag or a.inject, "expected_alert": a.alert, "service": a.service,
           "inject_started": began.isoformat(), "flip": flip.isoformat(), "inject_returned": now().isoformat(),
           "alerts_before": [list(k) for k in before]}
    seen, match = {}, None
    deadline = time.time() + a.timeout
    while time.time() < deadline:
        try:
            cur = alerts()
        except Exception as e:  # noqa: BLE001 (keep polling through a blip)
            print("poll error", e, flush=True)
            time.sleep(5)
            continue
        for x in cur:
            L = x["labels"]
            key = (L.get("alertname"), L.get("service_name"), L.get("span_name"))
            if key in before or key in seen:
                continue
            seen[key] = {"labels": L, "startsAt": x["startsAt"], "first_seen": now().isoformat()}
            print("new alert", key, x["startsAt"], flush=True)
            if L.get("alertname") == a.alert and (a.service is None or L.get("service_name") == a.service) and match is None:
                match = seen[key]
        if match:
            break
        time.sleep(5)
    res["all_alerts_seen"] = list(seen.values())
    if match:
        st = dt.datetime.fromisoformat(match["startsAt"].replace("Z", "+00:00"))
        fs = dt.datetime.fromisoformat(match["first_seen"])
        res.update(match=match, flip_to_startsAt_s=round((st - flip).total_seconds(), 1),
                   flip_to_first_seen_s=round((fs - flip).total_seconds(), 1))
        print(f"MATCH {a.alert} {a.service or ''}: startsAt +{res['flip_to_startsAt_s']}s, seen +{res['flip_to_first_seen_s']}s", flush=True)
    else:
        print(f"NO MATCH within {a.timeout} s", flush=True)
    with open(a.out, "w") as f:
        json.dump(res, f, indent=2)


if __name__ == "__main__":
    main()
