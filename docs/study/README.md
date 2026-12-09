# Usability study kit

A within-subjects comparison of **time to diagnosis**: how long an on-call
engineer takes from opening a firing alert to submitting the root cause,
using Pagerlane versus Grafana alone. Each environment's Grafana gets the
same data sources, the same alerts and the same time range as that
environment's Pagerlane (see "Grafana baseline" below).

An interview-only track, run separately and untimed, is in
[interviews/](interviews/README.md).

Nothing here contains results. Results go in the README's results table only
after real sessions, produced by `scripts/analyze_study.py`.

| File | What it is |
|---|---|
| [interview-guide.md](interview-guide.md) | Facilitator script: consent, warm-up, tasks, think-aloud prompts, debrief questions |
| [facilitator-checklist.md](facilitator-checklist.md) | Pre-session checklist: both environments, the switch, reset checks, the R3 pre-injection timing, the Grafana role check, the port 3000 override |
| [scenarios.md](scenarios.md) | The scripted faults (the three in the task set and the others that were tried), their known root causes and the grading rule. **Facilitator only** |
| [task-order.csv](task-order.csv) | Counterbalanced order for P1-P5 (generated, do not edit) |
| [results-template.csv](results-template.csv) | Columns of the harness export, which is the results file |
| [workflow-map.md](workflow-map.md) | Template for mapping each participant's actual diagnosis path |

## Design

* **Participants:** 5 engineers who have been on call for a web service.
  Record role and years on call; nothing that identifies them.
* **Conditions:** Pagerlane vs Grafana-only. Each participant does all three
  scenarios once, alternating tools, so each uses both tools.
* **Task set (3 tasks, at most 1 flag flip):**

  | ID | Environment | Fault | Alert | Recorded change? |
  |---|---|---|---|---|
  | S1 | OpenTelemetry Demo | `paymentFailure` flag set to 50% | `ServiceHighErrorRate` (payment) | yes, the flag flip |
  | R2 | Rigforge | object storage resets every connection; jobs fail 3 attempts | `RigforgeDeadLetters` | no |
  | R3 | Rigforge | both workers stopped while uploads arrive | `RigforgeQueueBacklog` | no |

  Pagerlane refuses to start with a study whose task set breaks these rules
  (`study.CheckTaskSet`). R1 (Redis restart) was run once but left out: its
  alert's name, `RigforgeRedisRestarted`, states the root cause.
* **Counterbalancing:** scenario order follows a Williams design for three
  conditions (a cyclic Latin square and its mirror, six sequences), which
  balances first-order carryover across the full set of six. Tools alternate
  within a participant and the starting tool alternates between participants.
  `go run ./cmd/pagerlane study-schedule -participants 5` regenerates
  `task-order.csv` from the configured scenarios.
* **Known imbalance:** five participants use five of the six sequences, so the
  design is incomplete: Pagerlane gets 8 tasks and Grafana 7, and S1 is done
  twice with Pagerlane and three times with Grafana (R2 and R3 the other way
  round). Report per-scenario medians next to the overall ones.
* **Measure:** seconds from opening the alert to submitting a root cause,
  timed on the server.
  * Pagerlane: starts when the participant opens the incident from the Alerts
    page (first open only); stops when they submit "Root cause" (`r`).
  * Grafana: the participant presses Start on the minimal timer page, then
    works in Grafana, then types the root cause on the same page.
* **Accuracy:** the facilitator grades each answer 1/0 against the scenario's
  root cause (see the grading rule in scenarios.md) in the `correct` column.

## Environments

The tasks span two stacks that cannot run side by side on one Docker VM:
both publish ports 8080, 9090, 9093, 3200 and 4317/4318, and the demo
alone needs about 4 GiB (docs/measurements.md).

| | OpenTelemetry Demo (S1) | Rigforge (R2, R3) |
|---|---|---|
| Start | `scripts/demo-up.sh` | Rigforge's `make obs-up` (in its repo), then `scripts/rigforge-up.sh` |
| Pagerlane | <http://localhost:8088> (`deploy/pagerlane.yaml`) | <http://localhost:8089> (`deploy/pagerlane.rigforge.yaml`) |
| Grafana baseline | <http://localhost:8080/grafana/> | <http://localhost:3000> (here :13000, see below) |
| Inject / reset | `scripts/scenarios/inject.sh S1` / `reset.sh` | `scripts/scenarios/rigforge.py inject R2` / `reset` |

With the schedule in task-order.csv, P1 to P4 switch environment once and
P5 twice. A switch is: stop one stack, start the other, wait for its
baseline. Do it during the 1-minute post-task questions and a short break,
and start the next stack's baseline early: Rigforge needs its job trickle
running for 10 minutes, the demo 15. Point both Pagerlanes at the same
Postgres (`-store postgres`, same `DATABASE_URL`) so the Study page and
the CSV export hold every session; with the in-memory store, export the
CSV before stopping a stack.

## Grafana baseline

The baseline is the environment's own Grafana, used anonymously with the
**same role in both: Viewer, with Explore** (`GF_AUTH_ANONYMOUS_ORG_ROLE=Viewer`,
`GF_USERS_VIEWERS_CAN_EDIT=true`). Rigforge's compose file already sets
these; for the demo, whose own grafana.ini makes anonymous visitors Admin,
Pagerlane's overlay (`deploy/demo/compose.pagerlane.yaml`) sets them. The
data sources are the ones Pagerlane reads, and the alerts are the same:

| Environment | Data sources | Alerts |
|---|---|---|
| OpenTelemetry Demo | Prometheus, Tempo, Jaeger, OpenSearch (logs) | the external Alertmanager data source (Alerting → choose Alertmanager) |
| Rigforge | Prometheus, Tempo, Loki, Pyroscope | the Alertmanager data source |

**Trace source per tool.**

| Environment | Pagerlane reads traces from | Grafana offers |
|---|---|---|
| OpenTelemetry Demo | **Tempo** (`routing.traces: tempo` in `deploy/pagerlane.yaml`; the demo collector sends every span to both Tempo and Jaeger) | **Tempo** (data source `pagerlane-tempo`, the same store and the same TraceQL Pagerlane sends: `{ resource.service.name = "payment" && status = error }`) and the demo's own **Jaeger** (`webstore-traces`) |
| Rigforge | Tempo | Tempo |

On a healthy demo the error-trace search returns nothing; that is correct,
not a broken data source. `{ resource.service.name = "payment" }` shows the
traces are there.

Start every Grafana task with the time range **Last 1 hour**, Pagerlane's
incident window. 

**Port 3000 conflict.** Rigforge's compose file publishes Grafana on
`127.0.0.1:3000`. On the study Mac another app (`open-webui`) holds 3000,
so Rigforge's Grafana container cannot start. The override: run the same
image on 13000, on Rigforge's network, with the same settings:

```sh
scripts/rigforge-grafana.sh up     # takes the shared Docker lock (CLAUDE.md)
```

The script sets the role itself (`GF_AUTH_ANONYMOUS_ORG_ROLE=Viewer`,
`GF_USERS_VIEWERS_CAN_EDIT=true`), so the Rigforge baseline does not depend
on Rigforge's compose file.

`deploy/pagerlane.rigforge.yaml` (`links:`) and
`deploy/rigforge/grafana-check.json` point at 13000; change both back to
3000 on a machine where 3000 is free. Remove the container afterwards
(`scripts/rigforge-grafana.sh down`).

`node scripts/grafana_baseline_check.mjs
deploy/rigforge/grafana-check.json OUTDIR` (and
`deploy/demo/grafana-check.json`) checks it before each session: the
anonymous role Grafana reports, one query per data source through the API
as an anonymous user, Explore opened with that query, and the firing
alerts. Results of the last check are in
docs/measurements.md.

## Before the first session

1. Start the environment of the participant's first task (see
   Environments) and wait until its Pagerlane shows no firing alerts. Leave
   it running for its baseline time.
2. Run one dry session yourself for each scenario. Note how long the alert
   takes to fire after injection on your machine; measured values are in
   docs/measurements.md (S1 on the full demo: 100.1 s and, on a re-run, 180.1 s from the flag flip to
   the alert's start in Alertmanager; R2 and R3: see scenarios.md).
3. Open Pagerlane's **Study** page (top nav). It shows the schedule for the
   selected participant.
4. Prepare two browser profiles: one for the participant (Pagerlane at the
   Alerts page, or Grafana Home), one for you (the Study page).

## Running one session (about 45 minutes)

1. Consent and warm-up (interview guide part 1). 5 minutes of guided tour of
   both tools on a healthy system. Do not open any incident during the tour.
2. For each of the participant's three tasks, in the listed order:
   1. If the task's environment differs from the last one, switch (see
      Environments). Run the scenario's reset command and wait until that
      Pagerlane's Alerts page is empty.
   2. On **that environment's** Pagerlane Study page, press **Arm task** for
      this task (its "Open Grafana" link goes to the same environment's
      Grafana).
      * Pagerlane task: arming stores the session in *this* browser. Arm it in
        the participant's browser profile (or hand over the laptop).
      * Grafana task: a timer page opens. Give that tab to the participant.
        After Start it shows an "Open Grafana" link. In Grafana, alerts from
        Pagerlane's rules are under Alerting → Active notifications with
        **Choose Alertmanager = Alertmanager** (on the demo the default,
        "Grafana", shows only the demo's own Grafana-managed rules, such as
        `CartAddItemHighLatency`, which is not part of any scenario). Show
        this in both Grafanas in the warm-up tour.
      * Re-arming a task (for example after an abandoned attempt) adds a row;
        `analyze_study.py` reports the abandoned row as superseded and stops
        if a task has two submitted attempts.
   3. Run the inject command shown in the row. Do not say which scenario it
      is. **R3 is the exception:** its rule has `for: 10m` (alert 610.3 s
      after the inject), so it is injected at least 11 minutes before its
      task, as the timing table in
      [facilitator-checklist.md](facilitator-checklist.md#r3-must-be-injected-early)
      says for each participant, and the task starts once the alert shows.
   4. When the alert fires (Pagerlane's Alerts page, or the Alertmanager
      notification you read aloud for Grafana tasks), say: "An alert has
      fired. Find the root cause and submit it."
   5. Think-aloud prompts only from the guide. Stop at 15 minutes; leave the
      task unsubmitted and note "timed out".
   6. Fill in the workflow map for this task right after it.
3. Debrief (interview guide part 3).

## After all sessions

1. Study page → **Export CSV** (or `GET /api/study/sessions.csv`).
2. Grade the `correct` column using scenarios.md. Keep the graded file
   outside the repo (`study-data/` is git-ignored).
3. `python3 scripts/analyze_study.py study-data/results.csv` prints the
   per-participant and overall medians, % change and accuracy as Markdown.
4. Paste that output into the README's results table, with the date and the
   number of participants. Report timeouts and ungraded answers as listed.

## Threats to validity (say these when reporting)

* **Change markers favour Pagerlane on S1 only.** S1 is a flag flip, which
  Pagerlane shows next to the anomaly and the demo's Grafana does not
  annotate. R2 and R3 involve no change; there Pagerlane's lead says "No
  flag flip or deploy ... in the 30 minutes before the anomaly" and the
  cause has to be found in charts, logs and traces, as in Grafana.
* **Two environments.** S1 is a web shop, R2 and R3 a job pipeline, and
  participants may know one kind of system better. Scenario and
  environment are confounded; report per-scenario medians.
* **Environment switches.** A switch adds a break that the other tasks do
  not have. Its position varies with the schedule; note its length.
* **R3's waiting time.** R3 is injected 11 minutes ahead. When it is task 1
  (P2, P5) the backlog builds during the warm-up, so the tour avoids
  Rigforge's dashboards; when it follows R2 (P1, P3) there is an extra wait
  for R2's alert to clear.
* **Rigforge's Grafana is better prepared than the demo's.** It has
  runbooks linked from alerts and a Queue health dashboard written for
  these failures, which helps the Grafana condition on R2 and R3.
* **Novelty and familiarity.** Participants know Grafana; Pagerlane is new.
  This works against Pagerlane, but the tour could also bias toward it.
* **Facilitator is the author.** Keep to the scripted prompts.
* **Small n.** Five participants support a direction and a rough magnitude,
  not a significance claim. Report medians and every participant's numbers.
* **Repeated environment.** The demo is not restarted between tasks, so
  residual effects of the previous fault can show in the charts. Reset waits
  for alerts to clear; check that error ratios are back to baseline.
