# Study scenarios (facilitator only)

**The task set is S1, R2 and R3** (`study:` in every deploy config): one
flag flip on the OpenTelemetry Demo and two faults on Rigforge that are not
changes. S2 and S3 below are kept for reference and dry runs; R1 was run
once and left out of the set because its alert's name states the cause.

## OpenTelemetry Demo scenarios (flag flips)

Each is one flagd feature flag in the OpenTelemetry Demo (3.1.0).
`scripts/scenarios/inject.sh S1|S2|S3` sets it; `scripts/scenarios/reset.sh`
turns every flag off and resolves open Pagerlane incidents. The behaviour
below was read from the demo source at tag 3.1.0.

| ID | Flag and variant | Alert that fires | Service |
|---|---|---|---|
| S1 | `paymentFailure` = `50%` | `ServiceHighErrorRate` | payment |
| S2 | `productCatalogFailure` = `on` | `ServiceHighErrorRate` | product-catalog |
| S3 | `kafkaQueueProblems` = `on` | `KafkaConsumerLagHigh` | fraud-detection |

### S1: Checkout payments failing (in the task set)

* **Mechanism:** `src/payment/charge.js` throws `Payment request failed.
  Invalid token. demo.user_context.loyalty_level=gold` for the share of
  Charge calls set by the flag. checkout and frontend fail as callers.
* **Root cause:** the paymentFailure feature flag was turned on (50%).
* **Also firing:** checkout and frontend may alert too. Opening either still
  counts; the task is the root cause.

### S2: Product pages erroring (not in the task set)

* **Mechanism:** `src/product-catalog/main.go` fails GetProduct when the
  flag evaluates true; the flag's targeting only matches product id
  `OLJCESPC7Z`, so one product's pages fail and others work.
* **Root cause:** the productCatalogFailure feature flag was turned on, so
  GetProduct fails for one product (OLJCESPC7Z).
* **How the flag is flipped:** this flag has a targeting rule, so the
  variant that matters is the rule's matched branch, not `defaultVariant`
  (flagd-ui and `inject.sh` both set the branch). The service logs nothing
  above INFO for this failure; the evidence is in the traces and the
  per-endpoint error ratio.

### S3: Order processing falling behind (not in the task set)

* **Mechanism:** `src/checkout/main.go` sends 100 extra copies of each order
  to Kafka; `src/fraud-detection/.../main.kt` sleeps 1 second per record.
  The `fraud-detection` consumer group lag grows. No request errors.
* **Root cause:** the kafkaQueueProblems feature flag was turned on, so the
  orders topic is flooded and the fraud-detection consumer slows down.
* **Verified on the full demo (2026-12-09):** the lag arrives in Prometheus
  as `kafka_consumer_group_lag_sum_ratio` with a `group` label;
  `kafka_consumer_group_lag` has no series. The rule uses the former and
  fired 76 s after the flag flip.

## Rigforge scenarios (no recorded change)

Rigforge's docker compose stack with its observability overlay, Pagerlane
on :8089 (`scripts/rigforge-up.sh`, which also submits one job a minute).
`scripts/scenarios/rigforge.py inject R1|R2|R3` causes a fault with
Rigforge's own fault hooks (toxiproxy in front of MinIO, the Redis and
worker containers); `rigforge.py reset` clears toxics, starts the workers,
waits for the queue to drain and resolves open Pagerlane incidents. The
alerts are Rigforge's own rules (`deploy/observability/prometheus/rules/
rigforge.yml` in its repo), unchanged. They set no `service_name`, so
Pagerlane's `alert_services` maps them to `rigforge-worker`, and the
incident says so.

Each was run once end to end on 2026-12-09 (Mac, Docker Desktop). Times are
from `scripts/measure_alert_latency.py --inject`, files in
docs/demo-run/rigforge/; screenshots in docs/img/scenarios/.

| ID | Inject | Alert | Inject → alert start (Alertmanager) | Root cause visible in Pagerlane? | Where |
|---|---|---|---|---|---|
| R1 | `docker restart rigforge-redis-1` | `RigforgeRedisRestarted` | 5.3 s | yes | Redis uptime chart drops to 0 in the anomaly window; top error log "worker loop error" ×2 at the restart. The alert's name already says it |
| R2 | toxiproxy `reset_peer` on MinIO, then 3 uploads | `RigforgeDeadLetters` | 94.7 s | yes, after a fix | Top error log: "job ... attempt N failed · botocore.exceptions.ConnectionClosedError: Connection was closed before we received a valid response from endpoint URL" (×17); the latest line names `toxiproxy:9000`, the object-storage endpoint. Dead-letter chart and the alert signal (5 ≥ 2). Lead: no flag flip or deploy |
| R3 | both workers stopped, then 8 uploads | `RigforgeQueueBacklog` | see R3 below | see R3 below | see R3 below |

### R1: Redis restarted (not in the task set)

* **Mechanism:** `docker restart rigforge-redis-1`. Redis has AOF
  persistence, so the streams survive; the worker loop errors once while
  Redis is away. Jobs then continue.
* **Root cause:** Redis restarted.
* **Why not in the task set:** the alert is named after the cause.

### R2: Motion jobs dead-lettered (in the task set)

* **Mechanism:** a toxiproxy `reset_peer` toxic in front of MinIO resets
  every connection from the worker (uploads from the browser go to MinIO
  directly through presigned URLs, so they still work). Each job's
  `download source` fails; botocore retries, the worker retries the job
  with backoff 5, 10, 20 s, and after 3 attempts the job goes to
  `jobs:dead`. Two dead letters in 15 minutes fire the alert.
* **Root cause:** object storage (MinIO via toxiproxy) resets connections,
  so the worker cannot download the uploaded videos and jobs fail all
  attempts. Nothing was deployed or flipped.
* **Evidence in Pagerlane:** the grouped error log with the exception
  (above), the failing traces of those jobs, the dead-letter chart. Before
  this run Pagerlane dropped the log's exception attributes and the top log
  only said "attempt failed"; that is fixed (log records keep
  `exception.type: exception.message`, and groups split by it).
* **Evidence in Grafana:** Loki `{service_name="rigforge-worker"} |=
  "failed"` shows the same lines with `exception_message`; Tempo shows the
  `s3.attempt_failed` events; the runbook linked from the alert points at
  `download source` span errors.
* **Side effect:** `RigforgeStageLatencyRegression` also fires (retries
  make the download stage slow). It appears in both tools.

### R3: Uploads waiting for processing (in the task set)

* **Mechanism:** `docker stop rigforge-worker-1 rigforge-worker-2`, then 8
  uploads. Nothing consumes the `jobs` stream; lag stays above 5 for the
  rule's 10 minutes.
* **Root cause:** no worker is running, so jobs are not consumed. Nothing
  was deployed or flipped.

## Grading rule

Mark `correct` = 1 when the answer names **the mechanism**: for S1 the flag
by name or an equivalent description ("a feature flag made payment fail
half its charges"); for R2 that object storage (S3, MinIO, the storage
endpoint) is refusing or dropping connections, so downloads fail ("the
worker can't reach object storage" counts; "jobs are failing" does not);
for R3 that the workers are down or not consuming ("no consumers on the
jobs stream" counts; "the queue is backed up" does not). The service alone ("payment is broken") is 0. Grade
before looking at the time column. If unsure, write the answer into the
workflow map and decide with a second person.
