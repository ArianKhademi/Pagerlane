# Telemetry conventions

This file is shared, word for word, by Pagerlane, Signalyard and Rigforge.
Change it in all three repositories or in none.

## Resource attributes (OpenTelemetry semantic conventions)

| Attribute | Meaning | Example |
|---|---|---|
| `service.name` | Logical service name | `checkout` |
| `service.version` | Version of the running build | `3.1.0` |
| `deployment.environment` | Environment the service runs in | `demo` |
| `k8s.namespace.name` | Kubernetes namespace | `otel-demo` |
| `k8s.pod.name` | Kubernetes pod | `checkout-7d9f8b-x2k4q` |
| `k8s.container.name` | Container within the pod | `checkout` |

Custom attribute:

| Attribute | Meaning | Example |
|---|---|---|
| `app.stage` | Pipeline stage the telemetry belongs to | `ingest` |

## Prometheus label names

Labels map one to one from the attributes above. No other label name is used
for the same concept anywhere.

| Resource attribute | Prometheus label |
|---|---|
| `service.name` | `service_name` |
| `deployment.environment` | `deployment_environment` |
| `k8s.namespace.name` | `k8s_namespace` |
| `k8s.pod.name` | `k8s_pod` |
| `app.stage` | `app_stage` |

## Logs

Logs are JSON objects with these fields:

| Field | Meaning |
|---|---|
| `trace_id` | W3C trace id (32 hex chars), empty when the log is outside a trace |
| `span_id` | W3C span id (16 hex chars), empty when the log is outside a span |
| `severity_text` | `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR` or `FATAL` |
| `service.name` | Same value as the resource attribute |
| `body` | The human-readable message |

Example:

```json
{"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"00f067aa0ba902b7","severity_text":"ERROR","service.name":"checkout","body":"payment request failed"}
```
