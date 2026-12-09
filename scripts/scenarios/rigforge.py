#!/usr/bin/env python3
"""Fault hooks for the Rigforge study scenarios (docker-compose stack with
observability: `make obs-up` in the Rigforge repo, or its containers
started again with `docker start`).

    rigforge.py submit [N]          upload N copies of docs/samples/power_jump.mp4 (default 1)
    rigforge.py trickle [SECONDS]   one job every SECONDS (default 60) until stopped: background traffic
    rigforge.py toxic reset|latency MS|clear
                                    object storage (MinIO behind toxiproxy) resets connections,
                                    answers MS ms late, or behaves again
    rigforge.py redis-restart       restart the Redis container
    rigforge.py workers stop|start  stop or start both worker containers
    rigforge.py wait-idle [SECONDS] wait until the jobs stream has no lag and nothing pending
    rigforge.py status              stream lag, pending, dead letters, toxics, workers
    rigforge.py inject R1|R2|R3     cause a study scenario (docs/study/scenarios.md)
    rigforge.py reset               undo every fault, wait for the queue to drain, resolve
                                    open Pagerlane incidents (PAGERLANE_URL, default :8089)
    rigforge.py cleanup             delete the assets this script created

Standard library only. Environment: RIGFORGE_DIR (default ../Rigforge next to
this repo), RIGFORGE_URL (http://localhost:8081, the web app, which proxies
/api and /issuer), TOXIPROXY_URL (http://localhost:8474), RIGFORGE_PROJECT
(compose project name, default rigforge).
"""
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RIGFORGE = Path(os.environ.get("RIGFORGE_DIR", ROOT.parent / "Rigforge"))
BASE = os.environ.get("RIGFORGE_URL", "http://localhost:8081").rstrip("/")
TOXI = os.environ.get("TOXIPROXY_URL", "http://localhost:8474").rstrip("/")
PROJECT = os.environ.get("RIGFORGE_PROJECT", "rigforge")
SAMPLE = RIGFORGE / "docs" / "samples" / "power_jump.mp4"
SUBJECT = "pagerlane-study"
WORKERS = [f"{PROJECT}-worker-1", f"{PROJECT}-worker-2"]
REDIS = f"{PROJECT}-redis-1"


def log(*a):
    print(time.strftime("%H:%M:%S"), *a, flush=True)


def req(method, url, body=None, headers=None, timeout=60):
    data = json.dumps(body).encode() if isinstance(body, (dict, list)) else body
    h = {"Content-Type": "application/json"} if isinstance(body, (dict, list)) else {}
    h.update(headers or {})
    r = urllib.request.Request(url, data=data, method=method, headers=h)
    with urllib.request.urlopen(r, timeout=timeout) as resp:
        raw = resp.read()
        return resp, (json.loads(raw) if raw and resp.headers.get_content_type() == "application/json" else raw)


def token():
    _, t = req("POST", f"{BASE}/issuer/token", {"sub": SUBJECT})
    return t["access_token"]


def api(tok, method, path, body=None):
    _, out = req(method, f"{BASE}{path}", body, {"Authorization": f"Bearer {tok}"})
    return out


def upload(tok, name):
    data = SAMPLE.read_bytes()
    up = api(tok, "POST", "/api/uploads", {"filename": SAMPLE.name, "size": len(data), "contentType": "video/mp4"})
    urls = api(tok, "POST", f"/api/uploads/{up['uploadId']}/parts", {"partNumbers": list(range(1, up["partCount"] + 1))})
    for part in urls["urls"]:
        n = part["partNumber"]
        chunk = data[(n - 1) * up["partSize"]: n * up["partSize"]]
        resp, _ = req("PUT", part["url"], chunk, {"Content-Length": str(len(chunk))})
        api(tok, "PUT", f"/api/uploads/{up['uploadId']}/parts/{n}", {"etag": resp.headers["ETag"].strip('"')})
    return api(tok, "POST", f"/api/uploads/{up['uploadId']}/complete", {"name": name})


def submit(n=1):
    tok = token()
    for i in range(int(n)):
        done = upload(tok, f"study {time.strftime('%H%M%S')} {i + 1}")
        log("submitted job", done["jobId"], "asset", done["assetId"])


def trickle(every=60):
    every = float(every)
    while True:
        try:
            submit(1)
        except (urllib.error.URLError, OSError, KeyError) as e:
            log("submit failed:", e)
        time.sleep(every)


def toxic(kind, ms=None):
    def clear():
        _, ts = req("GET", f"{TOXI}/proxies/minio/toxics")
        for t in ts:
            req("DELETE", f"{TOXI}/proxies/minio/toxics/{t['name']}")
    clear()
    if kind == "clear":
        log("object storage: no toxics")
        return
    if kind == "reset":
        body = {"name": "reset", "type": "reset_peer", "stream": "downstream", "attributes": {"timeout": 0}}
    elif kind == "latency":
        body = {"name": "latency", "type": "latency", "stream": "downstream", "attributes": {"latency": int(ms), "jitter": int(ms) // 4}}
    else:
        sys.exit(f"unknown toxic {kind}")
    req("POST", f"{TOXI}/proxies/minio/toxics", body)
    log(f"object storage: {kind} {ms or ''}".rstrip())


def docker(*args, check=True):
    return subprocess.run(["docker", *args], check=check, capture_output=True, text=True).stdout.strip()


def redis(*args):
    return docker("exec", REDIS, "redis-cli", *args)


def redis_restart():
    docker("restart", REDIS)
    log("redis restarted")


def workers(action):
    docker(action, *WORKERS)
    log(f"workers {action}: {', '.join(WORKERS)}")


def lag():
    # redis-cli prints the one group's fields as alternating name/value lines.
    out = redis("XINFO", "GROUPS", "jobs").split("\n")
    info = dict(zip(out[::2], out[1::2]))
    return int(info.get("lag") or 0), int(info.get("pending") or 0)


def wait_idle(seconds=600):
    deadline = time.time() + float(seconds)
    while time.time() < deadline:
        lg, pend = lag()
        if lg == 0 and pend == 0:
            log("idle: no lag, nothing pending")
            return
        time.sleep(5)
    sys.exit(f"still busy after {seconds}s: lag {lg}, pending {pend}")


def status():
    lg, pend = lag()
    dead = redis("XLEN", "jobs:dead")
    _, ts = req("GET", f"{TOXI}/proxies/minio/toxics")
    states = {w: docker("inspect", "-f", "{{.State.Status}}", w, check=False) for w in WORKERS}
    print(json.dumps({"lag": lg, "pending": pend, "dead_letters": int(dead or 0), "toxics": [t["name"] for t in ts], "workers": states}))


PAGERLANE = os.environ.get("PAGERLANE_URL", "http://localhost:8089").rstrip("/")


def inject(scenario):
    if scenario == "R1":  # Redis restarts under the job queue
        redis_restart()
    elif scenario == "R2":  # object storage resets every connection; jobs fail 3 attempts
        toxic("reset")
        submit(3)
    elif scenario == "R3":  # no worker is consuming while uploads keep arriving
        workers("stop")
        submit(8)
    else:
        sys.exit("usage: rigforge.py inject R1|R2|R3")
    log(f"injected {scenario}")


def reset():
    toxic("clear")
    workers("start")
    wait_idle(900)
    _, incs = req("GET", f"{PAGERLANE}/api/incidents")
    for i in incs:
        if i["status"] != "resolved":
            req("POST", f"{PAGERLANE}/api/incidents/{i['id']}/phase", {"phase": "review"},
                {"X-Pagerlane-User": "study-facilitator"})
            log("resolved incident", i["id"])
    log("reset done. Rigforge's alerts clear on their own: RigforgeDeadLetters after its 15 min window, "
        "RigforgeRedisRestarted after 10 min; wait for Pagerlane's Alerts page to be empty")


def cleanup():
    tok = token()
    assets = api(tok, "GET", "/api/assets")
    items = assets.get("assets", assets) if isinstance(assets, dict) else assets
    for a in items:
        try:
            api(tok, "DELETE", f"/api/assets/{a['id']}")
        except urllib.error.HTTPError as e:
            log("delete", a["id"], e.code)
    log(f"deleted {len(items)} assets of {SUBJECT}")


def lock_ensure():
    """Every command uses Docker or loads Rigforge: make sure Pagerlane holds
    the shared Docker VM lock (CLAUDE.md). scripts/rigforge-up.sh takes it and
    scripts/rigforge-down.sh releases it; this waits while another project
    holds it and never releases it."""
    lock = os.environ.get("DOCKER_LOCK_SH", str(Path.home() / "Documents/Projects/Signalyard/scripts/harness/docker-lock.sh"))
    subprocess.run([lock, "acquire"], check=True, env={**os.environ, "LOCK_PROJECT": "Pagerlane"})


def main():
    cmds = {"submit": submit, "trickle": trickle, "toxic": toxic, "redis-restart": redis_restart,
            "workers": workers, "wait-idle": wait_idle, "status": status, "cleanup": cleanup,
            "inject": inject, "reset": reset}
    if len(sys.argv) < 2 or sys.argv[1] not in cmds:
        sys.exit(__doc__)
    lock_ensure()
    cmds[sys.argv[1]](*sys.argv[2:])


if __name__ == "__main__":
    main()
