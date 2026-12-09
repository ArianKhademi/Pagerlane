# Facilitator checklist

Use this with [README.md](README.md) (design, environments, session
script) and [scenarios.md](scenarios.md) (root causes, grading). Times
below are from the runs in docs/measurements.md on one Mac (Docker VM
13,958 MiB); check them in your own dry run.

## Once, before the study day

- [ ] Docker has at least 10 GB of memory. Only **one** of the two stacks
      runs at a time: the demo and Rigforge both publish 8080, 9090, 9093,
      3200 and 4317/4318.
- [ ] **Port 3000.** Rigforge's Grafana publishes `127.0.0.1:3000`. If
      something else holds it (`lsof -iTCP:3000 -sTCP:LISTEN`; on the test
      Mac it was `open-webui`), run Rigforge's Grafana image on 13000
      instead, on Rigforge's network, with the same settings:

      ```sh
      docker run -d --name pagerlane-rigforge-grafana --network rigforge_default \
        -p 127.0.0.1:13000:3000 \
        -e GF_AUTH_ANONYMOUS_ENABLED=true -e GF_AUTH_ANONYMOUS_ORG_ROLE=Viewer \
        -e GF_USERS_VIEWERS_CAN_EDIT=true -e GF_SECURITY_ADMIN_PASSWORD=admin \
        -e GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH=/var/lib/grafana/dashboards/overview.json \
        rigforge-grafana
      ```

      Then set `links.grafana` in `deploy/pagerlane.rigforge.yaml` and
      `"grafana"` in `deploy/rigforge/grafana-check.json` to that port (both
      say 13000 today), and remove the container after the study
      (`docker rm -f pagerlane-rigforge-grafana`).
- [ ] One Postgres for both Pagerlanes (`-store postgres`, same
      `DATABASE_URL`), so the Study page and the CSV export hold every
      session. With the in-memory store, export the CSV before each switch.
- [ ] Dry run of every scenario on this machine; write down the
      inject-to-alert times next to the measured ones: S1 100.1 s and
      180.1 s, R2 94.7 s, R3 610.3 s.
- [ ] Print the participant's row of [task-order.csv](task-order.csv) and
      the timing plan below.

## Before each session

- [ ] Start the environment of the participant's **first** task:
  - Demo: `scripts/demo-up.sh`, then 15 minutes of load before any inject.
  - Rigforge: `make obs-up` in the Rigforge repo (or `docker start` its
    containers), then `scripts/rigforge-up.sh` (Pagerlane on :8089 and one
    job a minute), then 10 minutes before any inject.
- [ ] **Grafana role check.** Both Grafanas must give anonymous visitors the
      same role: Viewer, with Explore. Run, for the environment that is up:

      ```sh
      node scripts/grafana_baseline_check.mjs deploy/demo/grafana-check.json /tmp/gcheck      # demo
      node scripts/grafana_baseline_check.mjs deploy/rigforge/grafana-check.json /tmp/gcheck  # Rigforge
      ```

      The first line must say `"role":"Viewer"`, and every data source line
      `"http":200` with `rows` above 0 and no `explore_error_text`. (Tempo
      error-trace search can be 0 rows on a healthy demo; that is fine.)
- [ ] Reset and confirm a clean slate in the running environment:
  - Demo: `scripts/scenarios/reset.sh` until it prints `clear: no firing alerts`.
  - Rigforge: `scripts/scenarios/rigforge.py reset`, then wait until
    Pagerlane's Alerts page (:8089) is empty. `RigforgeDeadLetters` stays
    firing up to 15 minutes after the last dead letter, `RigforgeRedisRestarted`
    10 minutes after a restart.
  - `python3 scripts/scenarios/rigforge.py status` shows `lag 0`,
    `pending 0`, `toxics []`, both workers `running`.
- [ ] Two browser profiles: the participant's (that environment's Pagerlane
      Alerts page or Grafana Home) and yours (that Pagerlane's Study page).

## R3 must be injected early

`RigforgeQueueBacklog` has `for: 10m`: it fired **610.3 s** after the
inject. Inject R3 **at least 11 minutes before** the R3 task should start,
and start the task (arm it, then say "An alert has fired") only once
`RigforgeQueueBacklog` shows on that Pagerlane's Alerts page. Never inject
R3 while R2 is running: stopped workers stop the dead letters R2 needs.

| Participant | Order (environment) | When to inject R3 | Then |
|---|---|---|---|
| P1 | S1 (demo) → R2 → R3 (Rigforge) | right after R2's task, as soon as `rigforge.py reset` returns | start R3 when the backlog alert fires **and** `RigforgeDeadLetters` has cleared (up to 15 min after R2's last dead letter) |
| P2 | R3 → R2 (Rigforge) → S1 (demo) | 11 min before task 1: before consent and the tour | after R3: `rigforge.py reset` (19 queued jobs drained in 1.5 min), wait for the backlog alert to clear, inject R2 |
| P3 | R2 → R3 (Rigforge) → S1 (demo) | as P1: right after R2's reset | as P1 |
| P4 | S1 (demo) → R3 → R2 (Rigforge) | during the switch, 2 minutes after `rigforge-up.sh` | as P2 after R3 |
| P5 | R3 (Rigforge) → S1 (demo) → R2 (Rigforge) | 11 min before task 1, as P2 | switch to the demo after R3, and back to Rigforge before R2 (two switches) |

When R3 is task 1 (P2, P5), keep the warm-up tour off Rigforge's
dashboards (the queue panels would show the backlog building): use
Pagerlane's Alerts page and Grafana's Explore with an empty query.

## The switch between environments

- [ ] Export the Study CSV if Pagerlane uses the in-memory store.
- [ ] Stop the running stack: `scripts/demo-down.sh`, or
      `scripts/rigforge-down.sh` and stop Rigforge's containers.
- [ ] Start the other (see "Before each session"), run its Grafana role
      check and its reset. Wait for its baseline: 15 minutes for the demo, 10
      for Rigforge, and for R3 the 11 minutes above.
- [ ] Note the length of the break on the workflow map: it is a threat to
      validity that the other tasks do not have.

## Each task

- [ ] Run the scenario's reset and check that the alerts have cleared (above).
- [ ] Arm the task on **that environment's** Pagerlane Study page.
- [ ] Inject (R3: already injected; see the table).
- [ ] When the alert shows, say: "An alert has fired. Find the root cause
      and submit it." Grafana tasks start at **Last 1 hour**.
- [ ] Stop at 15 minutes. Fill in the workflow map.

## After the session

- [ ] Reset the running environment; leave it up only if the next session
      starts with it.
- [ ] At the end of the day: stop every stack you started, remove the
      port-13000 Grafana if you made one, and export the CSV.
