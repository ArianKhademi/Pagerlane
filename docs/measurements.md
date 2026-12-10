# Measurements

Every number below came from a command that was run, on the date given, in
the environment named. Nothing here is from study participants yet. Re-run
the commands to refresh them.

The first sections (tests, incident view timing, defects) were measured in
a 4-CPU, 15 GB Linux cloud container on 2026-12-07; the last section is the
full OpenTelemetry Demo run on a Mac mini on 2026-12-09.
"realstack" means `deploy/realstack` (real Prometheus v3.13.1, Alertmanager
v0.28.1, Tempo 2.8.2, OpenSearch 3.7.0, OpenTelemetry Collector contrib
0.159.0) fed by `backend/cmd/synthload` (three simulated services, 4 requests
per second, `paymentFailure` = 50%). Its error and latency values are
synthetic; its pipeline and APIs are real.

## Tests

| Result | Command |
|---|---|
| 63 Go tests passed, 0 failed (top-level tests; 7 more are skipped unless realstack is running) | `cd backend && PAGERLANE_TEST_DATABASE_URL=postgres://... go test -count=1 -v ./...` |
| 7 of 7 realstack adapter tests passed (the alert test waited 85 s for `ServiceHighErrorRate` to fire) | `cd backend && PAGERLANE_REALSTACK=1 go test -count=1 -v ./internal/datasource/realstack/` |
| 5 of 5 Playwright tests passed against realstack | `cd e2e && E2E_TARGET=realstack npx playwright test` |
| 5 of 5 Playwright tests passed against fakestack | `cd e2e && E2E_TARGET=fakestack npx playwright test` |
| 0 axe-core violations (WCAG 2.0/2.1 A and AA rules) on 5 pages (Alerts, Incident, Review, Audit, Study) in light and dark mode, in both runs above | `e2e/tests/a11y.spec.ts` |
| 34 of 34 colour pairs meet WCAG 2.1 AA; lowest text pair 5.41:1 (warning on warning background, light mode) | `cd frontend && npm run check:contrast` |
| 7 of 7 analysis-script tests passed | `python3 -m unittest scripts/test_analyze_study.py` |

## Incident view assembly time (realstack)

50 sequential requests for one incident (31-minute window, 16 s step, all
sections loaded, 0 section errors):

| | p50 | p95 | max |
|---|---|---|---|
| Server assembly (`build_duration_ms`: every data-source query plus analysis) | 114 ms | 132 ms | 163 ms |
| Client request time | 116 ms | 137 ms | 165 ms |

Command: `python3 scripts/bench_incident_view.py --id 11 -n 50`. This is
three services on one machine; the demo will be slower and should be
measured separately.

## Defects found by running against real backends

* OpenSearch rejected every log record once both `deployment.environment`
  and `deployment.environment.name` were on the resource, because dynamic
  mapping turns the dotted name into an object. Fixed in the collector
  transform (both realstack and the demo overlay).
* A previous fault inside the baseline window raised the baseline so far
  that the next fault was not detected ("no clear start"). Found while
  recording back-to-back incidents, the same pattern as consecutive study
  tasks. Fixed by leaving earlier incidents on the same service out of the
  baseline (`incident.EarlierIncidents`, with a unit test).
* The "Change just before" lead could show a change made after the anomaly
  started (the rollback itself). Fixed.

## Full OpenTelemetry Demo run, 2026-12-09

Machine: Mac mini (Mac16,10, Apple M4, 10 CPUs, 24 GB), macOS 26.6.2,
Docker Desktop (engine 29.10.1). Docker VM: 14,636,032,000 bytes of memory
(`docker info --format '{{.MemTotal}}'`), 10 CPUs. OpenTelemetry Demo
3.1.0 with the Pagerlane overlay (`scripts/demo-up.sh`), 32 containers.

### Startup and memory

| | Result | How |
|---|---|---|
| Startup | 163 s, from running `scripts/demo-up.sh` (images pulled and Pagerlane built in that time) until Pagerlane `/readyz` was ok (157 s), Prometheus had span metrics for `payment` (157 s) and the shop at localhost:8080 returned its page (163 s) | a script that timed `demo-up.sh` and then polled the three checks every 5 s |
| Steady state, ~10 min after ready | 3.97 GiB summed over the 32 demo containers; largest: opensearch 849 MiB, load-generator 571 MiB, kafka 565 MiB, ad 263 MiB, fraud-detection 219 MiB | `docker stats --no-stream` for `label=com.docker.compose.project=opentelemetry-demo`, summed (00:53:26Z) |
| Same moment, whole VM | 4,624 MiB used of 13,958 MiB; 8,802 MiB available | `free -m` in a throwaway container |

Grafana's limit was raised from the demo's 175M to 1G during the run (see
defects below), after this snapshot.

### Fault injection: flag flip to alert

Each fault was flipped alone after `scripts/scenarios/reset.sh` and at
least 2 minutes of baseline. Latency is from the flip to the alert's
`startsAt` in Alertmanager, polled every 5 s
(`scripts/measure_alert_latency.py`; raw results in
[docs/demo-run/faults/](demo-run/faults/)). All rules use `for: 1m`.

| Fault | Alert | Flip → startsAt | Root cause visible in Pagerlane | Notes |
|---|---|---|---|---|
| `paymentFailure` = 50% | ServiceHighErrorRate, payment `Charge` | 100.1 s | yes: "Change just before: paymentFailure off → 50%", grouped WARN log "Payment request failed. Invalid token", failing traces, exemplars | checkout `PlaceOrder` alerts too, as a caller |
| `cartFailure` = 50% | ServiceHighErrorRate, cart `EmptyCart` | 92.5 s | yes: change lead, grouped ERROR log "Wasn't able to connect to redis" | EmptyCart is ~0.03 req/s of cart's ~1.5 req/s |
| `productCatalogFailure` = on | ServiceHighErrorRate, product-catalog `GetProduct` | 132.4 s | yes: change lead, failing traces; no logs (the service logs nothing above INFO for this) | as shipped, the flip had no effect and nothing fired in 600 s (fixed) |
| `adHighCpu` = on | ServiceHighCpu, ad | 83.9 s | yes: change lead, alert-signal chart at ~4 cores | rule rewritten: the shipped metric does not exist |
| `kafkaQueueProblems` = on | KafkaConsumerLagHigh, fraud-detection | 76.4 s | yes: change lead, alert-signal chart of the lag, p95 latency 100 ms → 1.05 s | rule fixed: the shipped metric name does not exist |
| `paymentFailure` = 50%, again after reset | ServiceHighErrorRate, payment `Charge` | 73.7 s | yes; a new incident opened (#15) | the clean-reset check |

Screenshots of each incident view: [docs/img/demo-run/](img/demo-run/).

### Responder flow, Playwright and study harness

| What | Result | How |
|---|---|---|
| Full flow on `paymentFailure` (alert → spike click → note → handoff with note → root cause → flag rollback behind the confirmation → review export) | completed; `/api/audit` returned `chain_ok: true` with the rollback as two hash-linked entries (requested, succeeded); the incident timeline had all 8 steps; review export in [docs/demo-run/review-example.md](demo-run/review-example.md) | a Playwright script driving the UI, incident #10 |
| Playwright suite against the demo | 5 passed, 0 failed (117 s, including waiting for the alert) | `scripts/scenarios/inject.sh S1`, then `cd e2e && E2E_TARGET=demo npx playwright test --trace off` |
| Study dry run | one Pagerlane task (S1) and one Grafana-timer task (S2) completed and timed on the server; `/api/study/sessions.csv` exported, `correct` graded, and `python3 scripts/analyze_study.py` read both rows | a scripted pretend participant; its times measure the script, not a person, and are not results |

### Defects found on the full demo (all fixed)

* **Incident view never loaded** ("Loading the incident…" forever): a step
  with no requests is NaN in Prometheus; Go's JSON encoder refuses NaN after
  gin has written 200, so the body was empty. Non-finite points are dropped
  and the view is encoded before the status is written.
* **`productCatalogFailure` could not be injected or rolled back**: on demo
  3.1.0 the flag has a targeting rule whose matched branch is what flagd-ui
  edits; `defaultVariant` (what the scripts and Pagerlane's rollback
  changed) has no effect. Fixed in `scripts/lib.sh` and the flagd-ui
  provider.
* **OpenSearch dropped logs**: cart's Kestrel startup log has a plain `http`
  attribute; once indexed, every later log with `http.request.method` was
  rejected (259 records in the first 3 minutes). The collector moves it to
  `kestrel.http`.
* **Error logs empty for every fault**: no demo service logs at ERROR;
  payment's failures are WARN. The section shows WARN and above.
* **KafkaConsumerLagHigh and ServiceHighCpu could never fire**:
  `kafka_consumer_group_lag` and `jvm_cpu_recent_utilization_ratio` have no
  series. They now use `kafka_consumer_group_lag_sum_ratio` and the
  collector's docker_stats CPU counter (ad: ~0.01 cores at baseline, ~4.0
  with `adHighCpu`).
* **A flagd `EventStream` alert fired after flag writes**: long-lived
  streams end in an error status; the rule now ignores them.
* **Headline numbers diluted for one-endpoint faults**: tiles and charts
  showed cart's service-wide 0.4% while the alert said EmptyCart was at
  31%. They now follow the alert's `span_name`.
* **Nothing explained CPU and lag alerts**: the view now charts the alert
  rule's own expression with its threshold.
* **Study: Grafana timer page had no "Open Grafana" link** (meta links were
  sent with capitalised JSON keys), and **Grafana became unresponsive**
  (~8.4 CPU cores at the demo's 175M limit after opening Alerting; ~317 MiB
  and <2% CPU with 1G).
* Smaller: repeated axis labels at low values, "no data" instead of 0% for
  endpoints without errors, pluralisation, an abandoned study attempt
  reported as incomplete, `make-gif.sh` failing on macOS.

## Rigforge and Signalyard, 2026-12-09

Same Mac and Docker VM (13,958 MiB). One stack at a time: Signalyard's kind
cluster was stopped before Rigforge's compose stack started, and that stack
was stopped before the OpenTelemetry Demo started. Rigforge's own kind
cluster (`rigforge-control-plane`, ~2.7 GiB) and an unrelated `open-webui`
container were running throughout; they belong to other projects.

### Adapter tests

| Result | Command |
|---|---|
| Signalyard adapter: 11 of 11 unit tests passed, one of them on a response recorded from Signalyard's `/v1/correlate` | `cd backend && go test -count=1 -v ./internal/datasource/signalyard/` |
| Loki adapter: 7 of 7 unit tests passed, one of them on a response recorded from Rigforge's Loki | `cd backend && go test -count=1 -v ./internal/datasource/loki/` |
| Signalyard live test passed: 20 failing traces for payment (one with 5 spans across checkout, frontend, payment), 50 ERROR logs, log → trace → logs resolved | `PAGERLANE_SIGNALYARD=1 go test -count=1 -v ./internal/datasource/livetest/ -run Signalyard` (Signalyard on kind, synthload with `paymentFailure` on) |
| Loki live test passed: 5 rigforge-worker logs newest first; a trace_id lookup returned 4 logs from rigforge-api (1) and rigforge-worker (3); 0 WARN-or-above logs at that time | `PAGERLANE_RIGFORGE=1 go test -count=1 -v ./internal/datasource/livetest/ -run Loki` |
| Whole backend: 95 top-level tests passed, 12 skipped (need a live stack or Postgres), 0 failed | `cd backend && go test -count=1 -v ./...` |

### Signalyard: one incident fed by the unified query

synthload (`-metrics`, 4 rps) sent OTLP to Signalyard's Collector for 10
minutes, then `paymentFailure` was set to 50%. Signalyard has no alerting,
so a Prometheus that remote-reads Signalyard's Prometheus evaluated
`ServiceHighErrorRate` (`deploy/signalyard/compose.yaml`).

| Measure | Value | Source |
|---|---|---|
| Flip → alert `startsAt` (payment) | 81.4 s | `docs/demo-run/signalyard/paymentFailure.json` |
| Flip → Pagerlane first saw it | 100.2 s | same file |
| Incident view | error ratio 32.1% in the anomaly window vs 10.3% baseline; lead: the flag flip; top error log ×196 "Payment request failed. Invalid token."; 20 failing traces from `/v1/correlate` | `docs/img/signalyard/payment-incident.png` |

The baseline is not clean: the remote-read Prometheus also saw an earlier
3-minute test injection about 15 minutes before, which is inside the
baseline window (visible in the chart).

### Rigforge: faults that are not changes

Pagerlane on :8089 with `deploy/pagerlane.rigforge.yaml`, one job a minute
for about 9 hours before R2 and R3 (R1 ran after 2 minutes). Measured with
`scripts/measure_alert_latency.py --inject`.

| Scenario | Inject (UTC) | Inject → alert `startsAt` | → Pagerlane saw it | Root cause visible in Pagerlane | File |
|---|---|---|---|---|---|
| R1 Redis restart | 06:57:47 | 5.3 s | 5.4 s | yes: Redis uptime chart resets; "worker loop error" ×2 | `docs/demo-run/rigforge/R1-redis-restart.json` |
| R2 object storage resets connections | 16:05:18 | 94.7 s | 95.3 s | yes, after a fix: top error log carries `botocore.exceptions.ConnectionClosedError` (×17) | `docs/demo-run/rigforge/R2-object-storage-resets.json` |
| R3 workers stopped | 16:09:32 | 610.3 s (rule has `for: 10m`) | 614.0 s | yes, after a fix: "seconds since a worker last read the stream" climbs from the anomaly start; running worker containers drop to 0 | `docs/demo-run/rigforge/R3-workers-stopped.json` |

`rigforge.py reset` after R3 drained 19 queued jobs; the queue was idle
1.5 minutes after the workers restarted.

### Defects found on Rigforge and Signalyard

Fixed in Pagerlane:

* **The cause of R2 was not on screen.** The worker logs "job ... attempt N
  failed" and puts the cause in the OTel exception attributes, which
  Pagerlane dropped. Log records now keep `exception.type: message`, and
  log groups split by it.
* **R3's anomaly window started ten minutes late.** The backlog rule has
  `for: 10m`; without an error-ratio start the window began at the alert
  minus the rate window. It now starts where the rule's own condition began
  to hold.
* **A misleading consumers chart.** `redis_stream_group_consumers` stayed
  at 2 with both workers stopped (consumers stay registered). Replaced by
  running worker containers (cAdvisor; it drops about 5 minutes after the
  stop) and seconds since a worker last read the stream (climbs at once).
* **Rigforge's alerts have no `service_name`**, so the incident view had no
  service. `alert_services` in the config names one per alert; the Alerts
  list marks it as mapped by config.
* **Latency was meaningless on Rigforge** (below). It is read from
  Rigforge's job histograms instead of span metrics.

Found in the other projects, reported, not changed (they are their repos):

* **Rigforge: span metric buckets are nanoseconds.** The Collector's
  `spanmetrics` buckets are written as bare numbers (`[0.005, 0.01, ...]`),
  which it parses as durations in nanoseconds: every span lands in `+Inf`
  (`traces_span_metrics_duration_seconds_bucket` has `le` 1e-09 ... 1.6e-07).
  Fix there: `[5ms, 10ms, ...]`.
* **Rigforge: no `service_name` on its alert rules** (they route on
  `owner`), a gap against docs/conventions.md.
* **Rigforge: Grafana's port 3000** collides with any other local app on
  3000; here it ran as a copy of the same image on :13000.
* **Signalyard's query API** has no alerts, no PromQL, no error or severity
  filter and no search across services: Pagerlane uses it for traces and
  logs only, filters errors and severity itself, and reads metrics and
  alerts from Signalyard's Prometheus and an Alertmanager it adds.

### OpenTelemetry Demo: Grafana baseline and S1 re-run

The demo was started again (`scripts/demo-up.sh`, 16:24Z) after Rigforge's
stack was stopped.

| Check | Result | Source |
|---|---|---|
| Anonymous Explore, healthy system, last hour | Prometheus 200 (6 frames), Tempo 200 (0 error traces, as expected), Jaeger 200 (14 traces), OpenSearch 200 (6 ERROR logs); no login wall, no query error | `docs/img/grafana-baseline/demo-healthy/check.json` |
| S1 re-run: flip → `startsAt` (payment) | 180.1 s (first run: 100.1 s); Pagerlane saw it at 195.3 s | `docs/demo-run/S1-recheck.json` |
| Same moment in Grafana | Explore: Prometheus 12 frames, Tempo 7 error traces, Jaeger 37 traces, OpenSearch 9 ERROR logs; Grafana's Alertmanager view lists the same 2 firing alerts as Pagerlane (ServiceHighErrorRate on payment and checkout) | `docs/img/grafana-baseline/demo-S1/check.json` |
| Pagerlane lead on S1 | "Feature flag paymentFailure changed from "off" to "50%"" | `docs/img/scenarios/S1-payment-incident.png` |

Rigforge's Grafana (Grafana 13.0.14, anonymous Viewer with Explore) was
checked the same way: Prometheus, Tempo and Loki answered 200 with data on
a healthy system and during R2, and its Alertmanager view listed the same
alerts as Pagerlane (RigforgeDeadLetters and two
RigforgeStageLatencyRegression): `docs/img/grafana-baseline/rigforge-*`.
The `explore_error_text` field in those two Rigforge files came from an
earlier version of the script that matched the word "error" anywhere on
the page (it matched Loki's level legend); the screenshots show no error.
The demo's Grafana gives anonymous users the Admin role (its own
grafana.ini), Rigforge's the Viewer role with Explore.

### Docker lock windows for the results above (checked 2026-12-09)

The VM is shared with Signalyard and Rigforge (CLAUDE.md). Each result
above was taken while `~/.docker-vm.lock` said `pagerlane`, as the earlier
run's own commands and its lock guard's log show. Those locks were written
by hand, not with the shared script, but in each case the file was checked
to be absent first, and neither Signalyard's nor Rigforge's logs show a lock
of theirs before 16:50Z.

| Lock held (UTC) | Results |
|---|---|
| 06:31:17 – 06:59:11 | Signalyard paymentFailure 50% (flip 06:52:53, 81.4 s); R1 Redis restart (flip 06:57:47, 5.3 s); Rigforge Grafana check, healthy (06:57:37) |
| 16:04:43 – 16:42:28 | R2 (flip 16:05:18, 94.7 s); Rigforge Grafana check during R2 (16:09:28); R3 (flip 16:09:32, 610.3 s); demo Grafana check, healthy (16:29:20); S1 re-run (flip 16:36:43, 180.1 s); demo Grafana check during S1 (16:40:52) |

From 06:59:11 to 16:04:43 Pagerlane's Rigforge setup (Rigforge's compose
stack, `pagerlane-rigforge-grafana` and the job trickle) kept running with
no lock. No result above comes from that window, and the Signalyard and
Rigforge session logs show no lock of theirs in it. Between 16:55 and 17:38 the earlier run only polled
`docker ps`; it measured nothing.

### Rigforge Grafana re-check (18:22Z)

Lock taken with the shared script at 18:09:55Z. Rigforge's compose
containers were started (`docker start`, 18:10:45Z; not `rigforge-grafana-1`,
whose port 3000 is taken), then `scripts/rigforge-up.sh` (job trickle, one a
minute) and `scripts/rigforge-grafana.sh up` (18:11:41Z). After 10 minutes of
trickle (containers 10.0–10.9 GiB of the VM's 13.6 GiB, Signalyard's idle
kind node included), the check ran at 18:22:13Z
(`docs/img/grafana-baseline/rigforge-recheck/check.json`):

| Check | Result |
|---|---|
| Anonymous visitor | Grafana 13.0.14, `role: Viewer`, `signedIn: false`, `anonymousEnabled: true`, Explore opens with no login wall |
| Prometheus (stream lag) | 200, 1 frame, 23 rows, 28 ms |
| Tempo (rigforge-worker traces) | 200, 1 frame, 11 rows, 53 ms |
| Loki (rigforge-worker logs) | 200, 1 frame, 35 rows, 35 ms |
| Alertmanager view | 200, nothing firing; Alertmanager's own API and Pagerlane's `/api/alerts` also empty |

No Rigforge container restarted or was OOM-killed. Queue: lag 0, pending
0, both workers running (11 dead letters left from earlier runs). Everything
was stopped at 18:22:57Z and the lock released (status `free`).

An earlier role-only check at 17:43Z (Rigforge's stack stopped, so every
data source failed with "no such host") is in commit 6b873ef.

### Demo Grafana re-check (17:56Z)

Lock taken with the shared script at 17:49:32Z. The demo (`scripts/demo-up.sh`)
was ready at 17:50:24Z beside Signalyard's idle kind node; containers used
11.0–11.4 GiB of the VM's 13.6 GiB from then to 17:55:51Z. Check at 17:56:32Z
(`docs/img/grafana-baseline/demo-recheck/check.json`):

| Check | Result |
|---|---|
| Anonymous visitor | Grafana 13.1.0, `role: Viewer`, `signedIn: false`, `anonymousEnabled: true`, Explore opens with no login wall |
| Prometheus (webstore-metrics) | 200, 8 frames, 34 rows, 167 ms |
| Tempo (pagerlane-tempo, payment errors) | 200, 1 frame, 0 rows (no payment error traces) |
| Jaeger (webstore-traces, payment) | 200, 1 frame, 1 row |
| OpenSearch (webstore-logs, ERROR) | 200, 1 frame, 350 rows, 1635 ms |
| Alertmanager view | 200, 6 firing ServiceHighErrorRate: frontend GET /api/products/index, /api/products/[productId]/index, /api/recommendations and POST /api/checkout at 100%; frontend-proxy GET 20.4%, POST 7.9% |

Role and data sources work as the baseline needs, but the demo was **not
healthy**. With every flag off, `product-catalog` and `checkout` were being
OOM-killed at the demo's own 20 MiB memory limits (Docker events: `oom`, then
`die` exit 137). By 17:57:05Z `product-catalog` had restarted 21 times and
`checkout` 10 times, so the frontend failed its calls and the alerts above
fired. That is a demo-side problem, not a Grafana one. Before this check
counts as a healthy baseline, those limits need looking at (the earlier
16:29Z healthy check did not show it). The demo was brought down at 17:57Z,
which released the lock (status `free` at 17:57:28Z).

### Demo clean baseline: memory limits, Tempo, S1 (2026-12-09, 18:36–19:38Z)

All under Pagerlane's lock, taken with the shared script at 18:36:47Z and
released by `scripts/demo-down.sh` at 19:38:15Z. Signalyard's kind node
(about 7.8 GiB) ran beside the demo, idle.

**Memory limits** (`deploy/demo/compose.pagerlane.yaml`; upstream files unchanged):

| Service | Upstream | Now | Why |
|---|---|---|---|
| product-catalog | 20M, GOMEMLIMIT 16MiB | 64M, GOMEMLIMIT 48MiB | OOM-killed 21 times between 17:50 and 17:57Z, every flag off |
| checkout | 20M, GOMEMLIMIT 16MiB | 64M, GOMEMLIMIT 48MiB | OOM-killed 10 times in the same window |
| flagd | 75M, GOMEMLIMIT 60MiB | 160M, GOMEMLIMIT 128MiB | 15-min run 1 (18:37:51–18:53:12Z, 64M fix only): 0 restarts and 0 oom/die events, but flagd reached 60.8 MiB, ran at ~5–6 cores (GC at the soft limit) and from 18:45Z its callers cancelled ResolveBoolean (error ratio 2% → 61%); ServiceHighErrorRate fired on flagd with nothing injected |
| payment | 140M | 256M | the S1 service; peaked at 132.4 MiB (95%) in run 1 |

**15-minute run 2, every flag off** (19:06:11–19:21:27Z, all four limits):
0 restarts in every demo container, 0 `oom`/`die` Docker events, 0 alerts in
Alertmanager and 0 in Pagerlane. Peaks: product-catalog 45.2 MiB, checkout
39.8, payment 149.4, flagd 110.8 (it moved between 67 and 114 MiB; garbage
collection kept up, 0.8% CPU at the end). Closest to their own limits:
opensearch 976.7/1024, accounting 145.3/160, astronomy-db 70.8/80. None
restarted, but these are the next to watch. Docker containers peaked at
11.5 GiB of the VM's 13.6 GiB, Signalyard's node included.

**Tempo "0 rows" cause.** Not the data-source URL and not ingestion: Tempo
received spans (`tempo_distributor_spans_received_total`), and Tempo and
Jaeger held the same traces (one payment trace and 200 frontend traces in
the same windows). The check's only Tempo query was Pagerlane's own incident
query, `{ resource.service.name = "payment" && status = error }`, which is
rightly empty on a healthy demo. The check now also searches
`{ resource.service.name = "payment" }`. Separately, Pagerlane's
`links.traces` pointed at data source uid `tempo`, which the demo Grafana
does not have (its Tempo is `pagerlane-tempo`); fixed. Pagerlane reads demo
traces from Tempo; the study README says which source each tool uses.

**Baseline check** (19:22Z, `docs/img/grafana-baseline/demo-recheck/check.json`):
anonymous `role: Viewer`, Explore with no login wall; Prometheus 200 (11
frames, 248 rows); Tempo all payment traces 200 (20 rows); Tempo payment
error traces 200 (1 row); Jaeger 200 (44 rows); OpenSearch ERROR logs 200 (6
rows); Alertmanager view 200, nothing firing.

**S1 end to end** (`docs/demo-run/S1-clean-baseline.json`): after
`scripts/scenarios/reset.sh` and 2 minutes of baseline, paymentFailure 50%
at 19:31:20Z. ServiceHighErrorRate on payment (Charge) and on checkout
(PlaceOrder) started at 19:32:58Z: **97.6 s** from the flip to `startsAt`, and
Alertmanager listed it at 100.2 s (earlier runs: 100.1 s and 180.1 s). Pagerlane incident
17: lead "Feature flag paymentFailure changed from "off" to "50%"" (recorded
19:31:30Z), top log "Payment request failed. Invalid token." ×5, 4 error
traces, callers checkout, frontend, frontend-proxy, load-generator: as
before. `reset.sh` resolved it and the alerts cleared in 162 s.

An earlier injection at 19:22:43Z (254.7 s to `startsAt`) is not the result:
an incident opened at 16:40Z by the previous S1 re-run had never been
resolved (that run turned the flags off but skipped `reset.sh`), so
Pagerlane attached the new alert to it and showed the 16:36Z flip as the
lead. Run `reset.sh` after every S1, not only `all_flags_off`.

Also fixed: `demo_compose` now passes `DEMO_VERSION` itself. The demo's
`.env` says `latest`, so a direct `demo_compose up` pulled upstream's
`latest-*` images; the new recommendation image's health check needs `nc`,
which it lacks, so the frontend never started. Every result above ran on
the 3.1.0 images.

## Demo headroom for back-to-back 45-minute sessions (2026-12-09/10)

Lock: Pagerlane held `~/.docker-vm.lock` (shared script) from
2026-12-09T23:38:16Z to 2026-12-10T02:00:14Z. All runs below are inside
that window, OTel Demo 3.1.0, every flag off. Memory sampled with
`docker stats` every 30 s; restarts from `RestartCount`, plus
`docker events` `oom`/`die`; alerts from Alertmanager and Pagerlane.

Also removed: the 25 upstream `ghcr.io/open-telemetry/demo:latest-*` image
tags pulled by mistake earlier (unused; no container referenced them);
image storage went from 56.8 GB to 50.66 GB.

| Run | Window (UTC) | Restarts | OOM / die events | Alerts | Note |
|---|---|---:|---:|---:|---|
| 1 | 23:39:56–00:25:30 | 0 | 0 | 0 | Tempo reached 1007 of 1024 MiB at ~00:12 and refused pushes (200 "pusher failed") |
| 2 | 00:27:52–01:13:25 | 0 | 0 | 0 | Tempo fixed (24%); Kafka at 92% and still growing |
| 3 | 01:14:01–01:59:30 | 0 | 0 | 0 | Final limits; stack up since 23:39, so this is the third session back to back |

Changes, all in `deploy/demo/compose.pagerlane.yaml` and `deploy/demo/tempo.yaml`:

- Above ~85% in the 15-minute run of 2026-12-09 19:06Z: opensearch
  1024→1536M, accounting 160→256M, astronomy-db 80→128M, plus quote
  40→64M (82%) and fraud-detection 300→400M (81%). About 1.5x the peak.
- Tempo: the ingester kept 30 minutes of traces in memory before cutting a
  block, so it hit its limit ~31 minutes in. Now `max_block_duration: 5m`,
  limit 1G→2G, `GOMEMLIMIT=1600MiB`.
- 84–85% in run 1: valkey-cart and shipping 20→32M, ad 300→400M.
- Kafka grew without dropping back (465 MiB at 23:40, 547 at 01:13; 92%
  of 620M in run 2): 620→900M. Applied with `docker update` to the
  running container, so run 3 continued the same Kafka process.

Run 3, final limits: every service at or below 78% of its limit. Tempo
still logged 8 `context canceled` pushes: 31 of 200,795 spans (0.016%), in
short bursts during block flushes, with Tempo at most at 44% of its limit.
Jaeger lost none.

Peak memory as % of each limit (run 1 and 2 % against the limits in force then):

| Service | Limit (MiB) | Run 3 peak (MiB) | Run 3 | Run 2 | Run 1 |
|---|---:|---:|---:|---:|---:|
| quote | 64 (was 40) | 49.8 | 78% | 65% | 69% |
| flagd | 160 | 121.1 | 76% | 74% | 83% |
| currency | 20 | 15.1 | 76% | 70% | 72% |
| email | 100 | 72.3 | 72% | 69% | 73% |
| opensearch | 1536 (was 1024) | 1103.9 | 72% | 72% | 71% |
| payment | 256 | 176.8 | 69% | 40% | 43% |
| product-catalog | 64 | 43.1 | 67% | 77% | 62% |
| frontend-proxy | 90 | 60.6 | 67% | 68% | 61% |
| kafka | 900 (was 620) | 589.4 | 65% | 92% | 81% |
| checkout | 64 | 41.7 | 65% | 62% | 74% |
| shipping | 32 (was 20) | 19.6 | 61% | 64% | 85% |
| frontend | 250 | 152.0 | 61% | 67% | 61% |
| ad | 400 (was 300) | 238.2 | 60% | 57% | 84% |
| astronomy-db | 128 (was 80) | 72.5 | 57% | 58% | 55% |
| otel-collector | 400 | 223.1 | 56% | 68% | 55% |
| flagd-ui | 200 | 110.7 | 55% | 56% | 54% |
| valkey-cart | 32 (was 20) | 17.7 | 55% | 57% | 85% |
| accounting | 256 (was 160) | 140.9 | 55% | 51% | 51% |
| fraud-detection | 400 (was 300) | 219.7 | 55% | 54% | 55% |
| tempo | 2048 (was 1024) | 906.9 | 44% | 24% | 98% |
| prometheus | 400 | 171.2 | 43% | 43% | 30% |
| cart | 160 | 67.0 | 42% | 38% | 64% |
| alertmanager | 100 | 38.9 | 39% | 41% | 43% |
| load-generator | 1500 | 528.6 | 35% | 40% | 43% |
| jaeger | 1200 | 415.2 | 35% | 35% | 32% |
| opamp-server | 65 | 18.3 | 28% | 36% | 33% |
| grafana | 1024 | 286.8 | 28% | 20% | 34% |
| telemetry-docs | 100 | 15.4 | 15% | 15% | 18% |
| recommendation | 500 | 60.0 | 12% | 14% | 12% |
| image-provider | 120 | 13.7 | 11% | 13% | 10% |
