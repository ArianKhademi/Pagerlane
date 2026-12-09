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
