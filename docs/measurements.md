# Measurements

Every number below came from a command that was run, on the date given, in
the environment named. Nothing here is from the full OpenTelemetry Demo or
from study participants yet. Re-run the commands to refresh them.

Environment for all runs: a 4-CPU, 15 GB Linux cloud container, 2026-12-07.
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
