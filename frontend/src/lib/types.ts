// Types mirror the Go API (backend/internal/...). Field names follow
// docs/conventions.md where they name telemetry concepts.

export type Point = { t: string; v: number };

export type Alert = {
  fingerprint: string;
  alertname: string;
  state: string;
  severity: string;
  service_name: string;
  summary: string;
  description: string;
  labels: Record<string, string>;
  annotations: Record<string, string>;
  starts_at: string;
  silenced_by: string[] | null;
  /** service_name came from Pagerlane's alert_services config, not the alert's labels. */
  service_from_config?: boolean;
  incident_id?: number;
};

export type Phase = "detect" | "diagnose" | "mitigate" | "review";

export type Incident = {
  id: number;
  alert_fingerprint: string;
  alertname: string;
  service_name: string;
  severity: string;
  title: string;
  labels: Record<string, string>;
  status: "open" | "mitigated" | "resolved";
  phase: Phase;
  alert_starts_at: string;
  opened_at: string;
  impact_start: string | null;
  diagnosed_at: string | null;
  mitigated_at: string | null;
  resolved_at: string | null;
  root_cause: string;
  root_cause_by: string;
};

export type TimelineEvent = {
  id: number;
  incident_id: number;
  at: string;
  kind: "alert" | "action" | "note" | "role" | "phase" | "change" | "root_cause" | "follow_up";
  actor: string;
  summary: string;
  data: Record<string, unknown> | null;
};

export type RoleAssignment = { incident_id: number; role: string; holder: string; assigned_at: string; assigned_by: string };

export type Section = { ok: boolean; empty: boolean; error?: string; hint?: string };

export type Metric = { current: number | null; baseline: number | null };

export type Endpoint = {
  name: string;
  error_ratio: number | null;
  baseline_error_ratio: number | null;
  p95_ms: number | null;
  baseline_p95_ms: number | null;
  request_rate: number | null;
};

export type AffectedService = { service_name: string; relation: "caller" | "dependency"; error_spans: number; spans: number; traces: number };

export type Change = { id: number; at: string; kind: "flag" | "deploy"; service_name: string; summary: string; source: string; data: Record<string, unknown> };

export type LogRecord = { timestamp: string; trace_id: string; span_id: string; severity_text: string; "service.name": string; body: string; exception?: string };

export type LogGroup = {
  pattern: string;
  "service.name": string;
  severity_text: string;
  count: number;
  first_seen: string;
  last_seen: string;
  sample: LogRecord;
  trace_ids: string[] | null;
};

export type TraceSummary = { trace_id: string; root_service_name: string; root_span_name: string; start: string; duration_ms: number; has_error: boolean };

export type Exemplar = { labels: Record<string, string>; trace_id: string; span_id: string; value: number; t: string };

export type Window = {
  start: string;
  end: string;
  anomaly_start: string;
  anomaly_end: string;
  step_ns: number;
  anomaly_source: "metric" | "signal" | "alert";
  threshold: number;
  baseline: number;
};

export type IncidentView = {
  incident: Incident;
  window: Window;
  error_ratio: Metric;
  latency_p95_ms: Metric;
  request_rate: Metric;
  series: Record<string, Point[] | null>;
  scope?: string;
  /** Extra charts from Pagerlane's config (queue lag, consumers, a dependency's uptime). */
  charts?: { title: string; query: string; unit: string; points: Point[] | null; error?: string }[] | null;
  alert_signal?: { expr: string; op: string; threshold: number; points: Point[] | null } | null;
  endpoints: Endpoint[] | null;
  affected_services: AffectedService[] | null;
  changes: Change[] | null;
  /** The related change just before the anomaly, or a note saying there was none. */
  lead?: { change?: Change | null; note: string; window: string };
  log_groups: LogGroup[] | null;
  traces: TraceSummary[] | null;
  exemplars: Exemplar[] | null;
  sections: Record<string, Section>;
  roles: RoleAssignment[] | null;
  timeline: TimelineEvent[] | null;
  generated_at: string;
  build_duration_ms: number;
};

export type FocusResult = {
  start: string;
  end: string;
  traces: TraceSummary[] | null;
  log_groups: LogGroup[] | null;
  exemplars: Exemplar[] | null;
  sections: Record<string, Section>;
};

export type Span = {
  trace_id: string;
  span_id: string;
  parent_span_id: string;
  service_name: string;
  name: string;
  kind: string;
  start: string;
  duration_ms: number;
  is_error: boolean;
  status_message: string;
  attributes: Record<string, string>;
};

export type Trace = { trace_id: string; spans: Span[] };

export type Flag = {
  key: string;
  description: string;
  default_variant: string;
  variants: string[];
  suspect: boolean;
  changed_at?: string;
  services: string[] | null;
};

export type ActionKind = "flag_rollback" | "scale" | "silence";

export type ActionRequest = { kind: ActionKind; incident_id: number; params: Record<string, unknown> };

export type ActionPreview = {
  kind: ActionKind;
  title: string;
  effect: string;
  blast_radius: string;
  affected: string[] | null;
  undo: string;
  mitigates: boolean;
  available: boolean;
  unavailable_reason?: string;
  token?: string;
  expires_at: string;
};

export type AuditEntry = {
  id: number;
  at: string;
  actor: string;
  action: string;
  target: string;
  params: Record<string, unknown>;
  effect: string;
  blast_radius: string;
  outcome: "requested" | "succeeded" | "failed";
  error: string;
  incident_id: number | null;
  prev_hash: string;
  hash: string;
};

export type ReviewFacts = {
  impact_start: string | null;
  impact_end: string | null;
  impact_duration_ns: number | null;
  detection_time_ns: number | null;
  time_to_diagnosis_ns: number | null;
  time_to_mitigation_ns: number | null;
  actions_taken: number;
  actions_failed: number;
};

export type Scenario = { id: string; title: string; environment: string; flag?: string; variant?: string; inject: string; reset: string; alertname: string; service: string };
export type Assignment = { participant: string; task_position: number; scenario: string; tool: "pagerlane" | "grafana" };
export type StudySession = {
  id: number;
  participant: string;
  scenario: string;
  tool: "pagerlane" | "grafana";
  task_position: number;
  incident_id: number | null;
  created_at: string;
  started_at: string | null;
  submitted_at: string | null;
  answer: string;
  duration_ms: number | null;
};

export type Meta = {
  environment: string;
  version: string;
  datasources: { name: string; type: string; routed_signals: string[] | null }[];
  links: { grafana: string; prometheus: string; alertmanager: string; traces: string };
  roles: string[];
  phases: Phase[];
  study_enabled: boolean;
  scale: { available: boolean; reason: string };
  flags_enabled: boolean;
};
