# Pagerlane

Pagerlane is an incident-response console for the person who just got paged.
It takes a firing alert and walks the responder through **Detect → Diagnose →
Mitigate → Review** on one screen: how bad it is, when it started, what
changed just before, the grouped error logs, the failing traces, a one-click
jump from any spike to the traces and logs at that moment, safe and audited
actions, roles and handoffs, a timeline shared live with everyone on the
incident, and a review draft at the end.

It reads only through standard APIs (Prometheus, Alertmanager v2, Tempo or
Jaeger, OpenSearch or Loki, and Signalyard's correlation query API) behind a
small adapter interface, and is built to be studied: a usability-study kit
compares time to diagnosis against Grafana. It runs on three stacks: the
OpenTelemetry Demo, Rigforge (a video-to-motion job pipeline) and
Signalyard (a telemetry pipeline with a unified query API).

![Pagerlane walkthrough: alert, diagnosis, flag rollback, review](docs/img/walkthrough.gif)

*Recorded on the **full OpenTelemetry Demo 3.1.0** (Mac mini, Docker
Desktop, 2026-12-09) with `paymentFailure` at 50%: alert, incident view,
spike click to the failing traces and logs, root cause, flag rollback behind
the confirmation, review draft. 48 s. See
[How it was tested](#how-it-was-tested).*

## Contents

- [Architecture](#architecture)
- [Run it](#run-it)
- [Trigger faults](#trigger-faults)
- [Design summary](#design-summary)
- [Usability study](#usability-study)
- [How it was tested](#how-it-was-tested)
- [Conventions](#conventions)
- [Limits and known gaps](#limits-and-known-gaps)

## Architecture

```mermaid
flowchart LR
  subgraph demo["OpenTelemetry Demo (docker compose)"]
    svcs["shop services<br/>(OTel SDKs)"] --> col["OTel Collector<br/>+ conventions transform<br/>+ span metrics"]
    flagd["flagd + flagd-ui<br/>(fault injection)"] -.-> svcs
  end
  col -->|OTLP| tempo["Tempo"]
  col -->|OTLP| prom["Prometheus<br/>+ alert rules"]
  col -->|logs| os["OpenSearch"]
  prom --> am["Alertmanager"]

  subgraph pl["Pagerlane"]
    bff["Go BFF (Gin)<br/>DataSource adapters<br/>incident, actions, audit,<br/>review, study"]
    web["React + TS + Tailwind"]
    db[("PostgreSQL<br/>incidents, timeline,<br/>append-only audit log")]
    web <-->|REST + SSE| bff
    bff --- db
  end

  bff -->|HTTP API| prom
  bff -->|v2 API| am
  bff -->|search, trace| tempo
  bff -->|_search| os
  bff -->|read, write flags| flagd
  bff -.->|own traces, metrics| col
  grafana["Grafana<br/>(study baseline)"] --> prom & tempo & os & am
```

* **backend/**: Go 1.26, Gin. `internal/datasource` defines `MetricsSource`,
  `AlertsSource`, `TracesSource` and `LogsSource`; adapters for Prometheus,
  Alertmanager, Tempo, Jaeger, OpenSearch, Loki and Signalyard (traces and
  logs through `/v1/correlate`) register themselves by type. Which adapter
  serves which signal is config (`routing:`): Rigforge is config only
  (`deploy/pagerlane.rigforge.yaml`), Signalyard a new adapter plus config
  (`deploy/pagerlane.signalyard.yaml`).
* **frontend/**: React 19, TypeScript, Vite, Tailwind v4. Charts are
  hand-built SVG (one series each, anomaly band, baseline line, crosshair,
  table view).
* **Live updates**: server-sent events per incident (timeline, roles,
  presence).
* **Storage**: PostgreSQL. The audit log is hash-chained and a trigger
  rejects UPDATE, DELETE and TRUNCATE.
* **Dogfooding**: Pagerlane exports its own traces, metrics and JSON logs
  with the shared conventions to the same collector.

## Run it

### Full demo (needs Docker with about 10 GB of memory)

```sh
scripts/demo-up.sh        # clones opentelemetry-demo 3.1.0 into .demo/, adds the overlay, starts everything
open http://localhost:8088   # Pagerlane
open http://localhost:8080/grafana/   # Grafana (baseline)
scripts/demo-down.sh      # stop (add -v to drop data)
```

The overlay (`deploy/demo/`) adds Tempo, Alertmanager, Pagerlane's alert
rules and Prometheus config, a collector "extras" config with the
conventions transform and span-metric exemplars, Grafana data sources for
Tempo and Alertmanager, Postgres and Pagerlane itself.

### realstack (real backends, synthetic workload; runs in CI)

```sh
scripts/realstack-up.sh   # Prometheus, Alertmanager, Tempo, OpenSearch, collector, Postgres + synthload
cd backend && DATABASE_URL='postgres://pagerlane:pagerlane@localhost:5432/pagerlane?sslmode=disable' \
  PAGERLANE_ACTION_SECRET=dev go run ./cmd/pagerlane -config ../deploy/pagerlane.realstack.yaml -static ../frontend/dist
scripts/realstack-down.sh
```

`backend/cmd/synthload` simulates frontend → checkout → payment over OTLP and
serves a flagd-ui compatible API on :14001 where `paymentFailure` works as in
the demo. Its latencies and error counts are synthetic.

### UI development (no Docker)

```sh
cd backend && go run ./cmd/fakestack &      # test double for all the APIs; synthetic data
cd frontend && npm ci && npm run build
cd backend && PAGERLANE_ACTION_SECRET=dev go run ./cmd/pagerlane -store memory \
  -config ../deploy/pagerlane.fakestack.yaml -static ../frontend/dist
```

## Trigger faults

Faults are the demo's own flagd feature flags.

```sh
scripts/scenarios/inject.sh S1   # paymentFailure = 50%        -> ServiceHighErrorRate on payment
scripts/scenarios/inject.sh S2   # productCatalogFailure = on  -> ServiceHighErrorRate on product-catalog
scripts/scenarios/inject.sh S3   # kafkaQueueProblems = on     -> KafkaConsumerLagHigh on fraud-detection
scripts/scenarios/reset.sh       # all flags off, open incidents resolved, wait for alerts to clear
```

The other faults the rules cover have no study scenario; flip them with the
same helper:

```sh
bash -c 'source scripts/lib.sh; set_flag cartFailure 50%'   # -> ServiceHighErrorRate on cart EmptyCart
bash -c 'source scripts/lib.sh; set_flag adHighCpu on'      # -> ServiceHighCpu on ad
```

Rules are in `deploy/demo/rules/pagerlane-demo.yml` (`for: 1m`, so an alert
fires a few minutes after injection). For realstack, prefix with
`FLAGD_UI_URL=http://localhost:14001`; only S1 has an effect there.

On Rigforge (its compose stack with observability, then
`scripts/rigforge-up.sh`; Pagerlane on :8089) the faults are not changes,
and the alerts are Rigforge's own rules:

```sh
scripts/scenarios/rigforge.py inject R1   # Redis restart                  -> RigforgeRedisRestarted
scripts/scenarios/rigforge.py inject R2   # object storage resets, 3 jobs  -> RigforgeDeadLetters
scripts/scenarios/rigforge.py inject R3   # workers stopped, 8 jobs        -> RigforgeQueueBacklog (after 10 min)
scripts/scenarios/rigforge.py reset       # toxics off, workers on, queue drained, incidents resolved
```

## Design summary

Full reasoning in [docs/design.md](docs/design.md).

* **Reading order is the triage order**: how bad, the three leads (anomaly
  window, change just before, top error log), then evidence, then actions.
* **Progressive disclosure**: evidence sections collapse with a one-line
  summary and a single-key shortcut.
* **One click from spike to cause**: click any chart point for the failing
  traces, error logs and exemplars at that moment.
* **One vocabulary**: labels come from one file and attribute names are shown
  exactly as they appear in queries.
* **Safe actions**: flag rollback, scale and silence all preview the exact
  effect, blast radius and undo; execution is bound to the previewed state by
  a signed token and refused if anything changed; every step is in an
  append-only, hash-chained audit log and on the timeline.
* **Coordination**: incident commander, responder and communications roles;
  handoffs require a note; one live timeline.
* **Review draft**: computed facts (detection time, time to diagnosis, time
  to mitigation, actions, timeline, follow-ups) with "unknown" where data is
  missing; contributing factors are left for a person. Markdown export.
* **Keyboard first and accessible**: `? r m n i s c l t v Esc`; WCAG 2.1 AA
  contrast checked by script; axe-core checks in E2E; light and dark mode.

## Usability study

Within-subjects, 5 participants, 3 tasks each with known root causes, at
most one of them a flag flip: S1 (`paymentFailure` on the demo), R2 (object
storage failing on Rigforge) and R3 (workers down on Rigforge). Pagerlane
vs each environment's own Grafana with the same data sources, alerts and
time range (anonymous Explore checked by script), Williams-design
counterbalancing. An untimed interview-only track is in
[docs/study/interviews/](docs/study/interviews/README.md).
Pagerlane times diagnosis on the server from opening the alert to submitting
a root cause; the Grafana condition uses a minimal timer page. Kit:
[docs/study/](docs/study/README.md) (session script, interview guide,
scenarios and grading rule, task order, results template, workflow map) and
`scripts/analyze_study.py` (per-participant and median time to diagnosis, %
change vs baseline, accuracy).

### Results

No sessions have been run yet. This table stays empty until they are; it is
filled from `python3 scripts/analyze_study.py <graded export>`.

| Participant | Pagerlane, median time to diagnosis | Grafana, median time to diagnosis | % change |
|---|---|---|---|
| P1 | | | |
| P2 | | | |
| P3 | | | |
| P4 | | | |
| P5 | | | |
| **All tasks** | | | |

| Tool | Accuracy (correct / graded) |
|---|---|
| Pagerlane | |
| Grafana | |

## How it was tested

| What | Where | Runs in |
|---|---|---|
| Go unit tests: adapters (recorded API responses), registry, OTLP parsing, store, actions and confirmation tokens, audit chain, anomaly detection, review facts, study schedule, change watcher | `backend/**/*_test.go` | CI `go` |
| Postgres store, including the append-only audit trigger | `internal/store/postgres_test.go` | CI `go` (Postgres service) |
| Adapters against real Prometheus, Alertmanager, Tempo, OpenSearch and collector: convention labels, exemplars, the alert rule firing, silences, ss4o log mapping, log → trace correlation | `internal/datasource/realstack/` | CI `realstack` |
| Playwright E2E: alert → incident → spike click → live note in a second browser → handoff → root cause → flag rollback behind confirmation → review export → audit chain; error and help states; axe-core in light and dark | `e2e/tests/` | CI `e2e-fakestack` and `realstack`; `demo-e2e` on demand against the full OpenTelemetry Demo |
| Colour contrast of every text/background token pair | `frontend/scripts/contrast.mjs` | CI `frontend` |
| Study analysis arithmetic | `scripts/test_analyze_study.py` | CI `study-script` |

Measured results (test counts, axe and contrast checks, incident view
timing) and the commands that produced them are in
[docs/measurements.md](docs/measurements.md).

### Full OpenTelemetry Demo run (Mac mini, 2026-12-09)

Demo 3.1.0 plus the overlay, Docker VM with 14.6 GB: up in 163 s, 3.97 GiB
across 32 containers after 10 minutes. Each fault alone, after a reset;
latency is flag flip to the alert's `startsAt` in Alertmanager:

| Fault | Alert | Latency | Root cause visible in the incident view |
|---|---|---|---|
| `paymentFailure` 50% | ServiceHighErrorRate (payment) | 100.1 s | yes |
| `cartFailure` 50% | ServiceHighErrorRate (cart EmptyCart) | 92.5 s | yes |
| `productCatalogFailure` on | ServiceHighErrorRate (product-catalog) | 132.4 s | yes (traces; the service logs nothing for it) |
| `adHighCpu` on | ServiceHighCpu (ad) | 83.9 s | yes |
| `kafkaQueueProblems` on | KafkaConsumerLagHigh (fraud-detection) | 76.4 s | yes |

In every case the flag flip was the "Change just before" lead. The full
responder flow, the Playwright suite (5 of 5 passed) and a study dry run in
both conditions passed on the demo. The run found and fixed 11 defects that
the synthetic environments could not show, among them an incident view that
never loaded (NaN in a Prometheus series), a flag that the scripts and the
rollback could not flip (`productCatalogFailure` is targeted), two alert
rules on metrics the demo does not export, and a Grafana that froze at the
demo's memory limit. Details in
[docs/measurements.md](docs/measurements.md#full-opentelemetry-demo-run-2026-12-09).

### Rigforge and Signalyard (same Mac, 2026-12-09)

One stack at a time. Latency is the inject to the alert's `startsAt`:

| Stack | Fault | Alert | Latency | Root cause visible |
|---|---|---|---|---|
| Signalyard | `paymentFailure` 50% (synthload) | ServiceHighErrorRate (payment) | 81.4 s | yes; traces and logs from Signalyard's unified query |
| Rigforge | R1 Redis restart | RigforgeRedisRestarted | 5.3 s | yes: Redis uptime chart, worker loop errors |
| Rigforge | R2 object storage resets connections | RigforgeDeadLetters | 94.7 s | yes, after a fix: `ConnectionClosedError` in the top error log |
| Rigforge | R3 workers stopped | RigforgeQueueBacklog (`for: 10m`) | 610.3 s | yes, after a fix: worker idle time, running worker containers |
| Demo (re-run) | `paymentFailure` 50% | ServiceHighErrorRate (payment) | 180.1 s | yes; lead is the flag flip |

On Rigforge the "Change just before" lead said "No flag flip or deploy on
rigforge-worker or its dependencies in the 30 minutes before the anomaly"
for all three. The runs found five defects in Pagerlane, all fixed (log
exceptions dropped, an anomaly window ten minutes late for `for:` rules, a
consumers chart that never dropped, alerts without `service_name`, latency
from broken span-metric buckets), and gaps in Rigforge and Signalyard that
are reported, not changed. Details in
[docs/measurements.md](docs/measurements.md#rigforge-and-signalyard-2026-12-09).

The realstack run found a real pipeline bug: OpenSearch rejected every log
once both `deployment.environment` and `deployment.environment.name` were
present (dynamic mapping makes the dotted name an object). The collector
transform now keeps the convention key and drops the other for logs.

## Conventions

Pagerlane, Signalyard and Rigforge share one telemetry schema: OTel resource
attributes, the Prometheus labels they map to, and the JSON log fields
([docs/conventions.md](docs/conventions.md)). The three files say they are
identical but are not word for word today: Rigforge's and Signalyard's
versions add project-specific tables. The names they define agree, and the
Loki live test checks the ones Pagerlane reads (`service_name`, `trace_id`,
`span_id`, `severity_text`).

## Limits and known gaps

* **Each stack was run on one machine** (Mac mini, 2026-12-09), each
  scenario once (S1 twice: 100.1 s and 180.1 s to alert). Alert latencies
  will differ on other hardware; the `ServiceHighCpu` rule watches only
  the ad container.
* **Alerts that are not about errors** (CPU, consumer lag) show their signal
  only when the rule is a simple `<expr> <op> <number>`, and only while
  Pagerlane can read the alert's generator URL.
* **No authentication.** The user is a name stored in the browser and sent as
  a header; fine for a demo, not for production.
* **Scale is unavailable on docker compose** (single named containers). The
  Kubernetes scaler is implemented and unit-tested but not run against a
  cluster.
* **Flag flips are recorded while Pagerlane is watching.** A flag already on
  at startup is shown as "on when Pagerlane started watching; set time
  unknown".
* **The study spans two environments** (S1 on the demo, R2 and R3 on
  Rigforge), which cannot run side by side on one Docker VM; participants
  switch once or twice. Only S1 is a change Pagerlane can point at. See the
  threats to validity in [docs/study/README.md](docs/study/README.md).
* **Signalyard's query API has no alerts or PromQL**, so on Signalyard
  Pagerlane reads metrics from its Prometheus and alerts from an
  Alertmanager this repo adds.

## License

Apache-2.0. `deploy/demo/prometheus-config.yaml` is derived from the
OpenTelemetry Demo (Apache-2.0).
