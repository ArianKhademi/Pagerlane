#!/usr/bin/env python3
"""Time how long Pagerlane takes to assemble the incident view.

Calls GET /api/incidents/<id> N times (sequentially) and reports the
server-side assembly time (build_duration_ms in the response: all data
source queries plus analysis) and the client-observed request time.

    python3 scripts/bench_incident_view.py --id 7 -n 50

The numbers describe the environment it ran against (say which one when you
quote them): realstack has a three-service synthetic workload, the demo has
about 20 services.
"""
import argparse
import json
import statistics
import time
import urllib.request


def pct(xs, p):
    xs = sorted(xs)
    k = (len(xs) - 1) * p / 100
    lo, hi = int(k), min(int(k) + 1, len(xs) - 1)
    return xs[lo] + (xs[hi] - xs[lo]) * (k - lo)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--url", default="http://localhost:8088")
    ap.add_argument("--id", type=int, required=True)
    ap.add_argument("-n", type=int, default=50)
    a = ap.parse_args()
    server, client, failed = [], [], 0
    for _ in range(a.n):
        t0 = time.perf_counter()
        with urllib.request.urlopen(f"{a.url}/api/incidents/{a.id}") as r:
            v = json.load(r)
        client.append((time.perf_counter() - t0) * 1000)
        server.append(v["build_duration_ms"])
        failed += sum(1 for s in v["sections"].values() if not s.get("ok"))
    out = {
        "n": a.n,
        "server_build_ms": {"p50": statistics.median(server), "p95": pct(server, 95), "max": max(server)},
        "client_request_ms": {"p50": round(statistics.median(client), 1), "p95": round(pct(client, 95), 1), "max": round(max(client), 1)},
        "sections_failed": failed,
        "time_window": {"start": v["window"]["start"], "end": v["window"]["end"], "step_s": v["window"]["step_ns"] / 1e9},
    }
    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    main()
