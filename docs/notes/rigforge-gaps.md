# Rigforge: two gaps found while connecting Pagerlane

For the Rigforge session. Found on 2026-12-09 while running Pagerlane
against Rigforge's docker compose stack with the observability overlay
(Rigforge at `c82f200`). Nothing was changed in the Rigforge repo;
Pagerlane works around both (`deploy/pagerlane.rigforge.yaml`).

## 1. Span-metric buckets are read as nanoseconds

**Where:** `deploy/observability/collector/config.yaml:58-62`

```yaml
spanmetrics:
  histogram:
    unit: s
    explicit:
      buckets: [0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 40, 80, 160]
```

The `spanmetrics` connector's explicit buckets are durations. A bare
number is taken as nanoseconds and truncated, so the bounds are 0 ns
(0.005 to 0.5), 1 ns, 2 ns, 5 ns, ... 160 ns. `unit: s` only changes how
they are exported. Every real span is longer than 160 ns, so all of them
land in `+Inf`.

**Evidence** (compose Prometheus, 2026-12-09, after real jobs had run):

```
traces_span_metrics_duration_seconds_bucket{service_name="rigforge-worker",span_name="process job"}
le=0.0 → 0   le=1e-09 → 0   le=2e-09 → 0   le=5e-09 → 0   le=1e-08 → 0
le=2e-08 → 0 le=4e-08 → 0   le=8e-08 → 0   le=1.6e-07 → 0  le=+Inf → 2
```

`histogram_quantile(0.95, ...)` over this returns the top finite bound:
p95 for the worker came out as 0.00016 ms. Rigforge's own job histogram
for the same jobs (`rigforge_job_duration_seconds`, with correct buckets)
gave a p95 of 9750 ms.

**Effect:** any p95/p99, latency panel or alert built on
`traces_span_metrics_duration_seconds` is wrong. `traces_span_metrics_calls_total`
is unaffected. `docs/observability/labels.md:45` documents the intended
bounds in seconds, so the docs and the config disagree.

**Suggested fix:** give the bounds units:

```yaml
      buckets: [5ms, 10ms, 25ms, 50ms, 100ms, 250ms, 500ms, 1s, 2.5s, 5s, 10s, 20s, 40s, 80s, 160s]
```

Then check that `traces_span_metrics_duration_seconds_bucket` shows `le`
values of `0.005` to `160` and that a p95 is in the right range next to
`rigforge_job_duration_seconds`. Kubernetes collector configs that copy
this block need the same change (none was found in the repo at `c82f200`).

## 2. Alert rules carry no service_name label

**Where:** `deploy/observability/prometheus/rules/rigforge.yml`, in the
labels blocks of every rule: RigforgeDeadLetters (lines 12-14),
RigforgeQueueBacklog (25-27), RigforgeStageLatencyRegression (45-47),
RigforgeRedisRestarted (57-59), RigforgeCrashLooping (72-74). Each sets
only `severity` and `owner: rigforge-pipeline`.

`docs/conventions.md` maps `service.name` to the `service_name` label, and
Pagerlane (like other tools that follow the convention) uses that label to
tell which service an alert is about. Rigforge's rules read Redis and
cAdvisor metrics, which have no `service_name`, so the alerts arrive
without one:

```
GET http://localhost:9093/api/v2/alerts  (2026-12-09, during scenario R2)
labels: {"alertname":"RigforgeDeadLetters","owner":"rigforge-pipeline","severity":"warning"}
```

**Effect:** a tool cannot link the alert to the service's metrics, logs
and traces without its own mapping. Pagerlane now has one
(`alert_services:` in its config) and marks such alerts as mapped by
config.

**Suggested fix:** add a static label naming the service that owns the
symptom, next to `owner`. All four pipeline rules are about the job
consumer:

```yaml
        labels:
          severity: warning
          owner: rigforge-pipeline
          service_name: rigforge-worker
```

For RigforgeCrashLooping, take it from the pod's container instead
(`label_replace(..., "service_name", "rigforge-$1", "container", "(.*)")`)
so an api crash loop is not labelled as the worker. Alertmanager routing
on `owner` is unaffected. `rigforge_test.yml` (promtool tests) will need
the extra label in its expected alerts.
