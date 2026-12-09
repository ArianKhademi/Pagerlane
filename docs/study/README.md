# Usability study kit

A within-subjects comparison of **time to diagnosis**: how long an on-call
engineer takes from opening a firing alert to submitting the root cause,
using Pagerlane versus Grafana alone (the OpenTelemetry Demo's own Grafana,
with its stock dashboards and its Prometheus, Jaeger and OpenSearch data
sources, plus the Tempo and Alertmanager data sources Pagerlane's overlay adds).

Nothing here contains results. Results go in the README's results table only
after real sessions, produced by `scripts/analyze_study.py`.

| File | What it is |
|---|---|
| [interview-guide.md](interview-guide.md) | Facilitator script: consent, warm-up, tasks, think-aloud prompts, debrief questions |
| [scenarios.md](scenarios.md) | The three scripted faults, their known root causes and the grading rule. **Facilitator only** |
| [task-order.csv](task-order.csv) | Counterbalanced order for P1-P5 (generated, do not edit) |
| [results-template.csv](results-template.csv) | Columns of the harness export, which is the results file |
| [workflow-map.md](workflow-map.md) | Template for mapping each participant's actual diagnosis path |

## Design

* **Participants:** 5 engineers who have been on call for a web service.
  Record role and years on call; nothing that identifies them.
* **Conditions:** Pagerlane vs Grafana-only. Each participant does all three
  scenarios once, alternating tools, so each uses both tools.
* **Counterbalancing:** scenario order follows a Williams design for three
  conditions (a cyclic Latin square and its mirror, six sequences), which
  balances first-order carryover across the full set of six. Tools alternate
  within a participant and the starting tool alternates between participants.
  `go run ./cmd/pagerlane study-schedule -participants 5` regenerates
  `task-order.csv` from the configured scenarios.
* **Known imbalance:** five participants use five of the six sequences, so the
  design is incomplete: Pagerlane gets 8 tasks and Grafana 7, and S1 is done
  twice with Pagerlane and three times with Grafana (S2 and S3 the other way
  round). Report per-scenario medians next to the overall ones.
* **Measure:** seconds from opening the alert to submitting a root cause,
  timed on the server.
  * Pagerlane: starts when the participant opens the incident from the Alerts
    page (first open only); stops when they submit "Root cause" (`r`).
  * Grafana: the participant presses Start on the minimal timer page, then
    works in Grafana, then types the root cause on the same page.
* **Accuracy:** the facilitator grades each answer 1/0 against the scenario's
  root cause (see the grading rule in scenarios.md) in the `correct` column.

## Before the first session

1. Start the demo: `scripts/demo-up.sh`, then wait until the shop loads at
   <http://localhost:8080> and Pagerlane at <http://localhost:8088> shows no
   firing alerts. Leave it running for 15 minutes so baselines exist.
2. Run one dry session yourself for each scenario. Note how long the alert
   takes to fire after injection on your machine. On the full-demo dry run
   (Mac mini, 2026-12-09) it took 100 s (S1), 132 s (S2) and 76 s (S3) from
   the flag flip to the alert's start in Alertmanager; see
   docs/measurements.md.
3. Open Pagerlane's **Study** page (top nav). It shows the schedule for the
   selected participant.
4. Prepare two browser profiles: one for the participant (Pagerlane at the
   Alerts page, or Grafana Home), one for you (the Study page).

## Running one session (about 45 minutes)

1. Consent and warm-up (interview guide part 1). 5 minutes of guided tour of
   both tools on a healthy system. Do not open any incident during the tour.
2. For each of the participant's three tasks, in the listed order:
   1. `scripts/scenarios/reset.sh` and wait for "clear: no firing alerts".
   2. On the Study page, press **Arm task** for this task.
      * Pagerlane task: arming stores the session in *this* browser. Arm it in
        the participant's browser profile (or hand over the laptop).
      * Grafana task: a timer page opens. Give that tab to the participant.
        After Start it shows an "Open Grafana" link. In Grafana, alerts from
        Pagerlane's rules are under Alerting → Active notifications with
        **Choose Alertmanager = Alertmanager** (the default, "Grafana", shows
        only the demo's own Grafana-managed rules, such as
        `CartAddItemHighLatency`, which is not part of any scenario). Show
        this in the warm-up tour.
      * Re-arming a task (for example after an abandoned attempt) adds a row;
        `analyze_study.py` reports the abandoned row as superseded and stops
        if a task has two submitted attempts.
   3. `scripts/scenarios/inject.sh <scenario>` (as shown in the row). Do not
      say which scenario it is.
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

* **Change markers favour Pagerlane.** All three faults are flag flips, and
  Pagerlane shows flag flips next to the anomaly. Grafana has no flag
  annotation in the demo. That is part of what Pagerlane is for, but a fault
  that is not a recorded change (for example a dependency outage) would test
  a different thing.
* **Novelty and familiarity.** Participants know Grafana; Pagerlane is new.
  This works against Pagerlane, but the tour could also bias toward it.
* **Facilitator is the author.** Keep to the scripted prompts.
* **Small n.** Five participants support a direction and a rough magnitude,
  not a significance claim. Report medians and every participant's numbers.
* **Repeated environment.** The demo is not restarted between tasks, so
  residual effects of the previous fault can show in the charts. Reset waits
  for alerts to clear; check that error ratios are back to baseline.
