# Study scenarios (facilitator only)

Each scenario is one flagd feature flag in the OpenTelemetry Demo (3.1.0).
`scripts/scenarios/inject.sh S1|S2|S3` sets it; `scripts/scenarios/reset.sh`
turns every flag off and resolves open Pagerlane incidents. The behaviour
below was read from the demo source at tag 3.1.0.

| ID | Flag and variant | Alert that fires | Service |
|---|---|---|---|
| S1 | `paymentFailure` = `50%` | `ServiceHighErrorRate` | payment |
| S2 | `productCatalogFailure` = `on` | `ServiceHighErrorRate` | product-catalog |
| S3 | `kafkaQueueProblems` = `on` | `KafkaConsumerLagHigh` | fraud-detection |

## S1: Checkout payments failing

* **Mechanism:** `src/payment/charge.js` throws `Payment request failed.
  Invalid token. demo.user_context.loyalty_level=gold` for the share of
  Charge calls set by the flag. checkout and frontend fail as callers.
* **Root cause:** the paymentFailure feature flag was turned on (50%).
* **Also firing:** checkout and frontend may alert too. Opening either still
  counts; the task is the root cause.

## S2: Product pages erroring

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

## S3: Order processing falling behind

* **Mechanism:** `src/checkout/main.go` sends 100 extra copies of each order
  to Kafka; `src/fraud-detection/.../main.kt` sleeps 1 second per record.
  The `fraud-detection` consumer group lag grows. No request errors.
* **Root cause:** the kafkaQueueProblems feature flag was turned on, so the
  orders topic is flooded and the fraud-detection consumer slows down.
* **Verified on the full demo (2026-12-09):** the lag arrives in Prometheus
  as `kafka_consumer_group_lag_sum_ratio` with a `group` label;
  `kafka_consumer_group_lag` has no series. The rule uses the former and
  fired 76 s after the flag flip.

## Grading rule

Mark `correct` = 1 when the answer names **the mechanism**, either the flag
by name or an equivalent description ("a feature flag made payment fail
half its charges"). The service alone ("payment is broken") is 0. Grade
before looking at the time column. If unsure, write the answer into the
workflow map and decide with a second person.
