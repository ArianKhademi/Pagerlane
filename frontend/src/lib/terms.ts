// One vocabulary everywhere, taken from docs/conventions.md and the responder
// flow. Components import labels from here instead of writing their own.
import type { Phase } from "./types";

export const TERMS = {
  serviceName: "service.name",
  serviceVersion: "service.version",
  environment: "deployment.environment",
  errorRatio: "Error ratio",
  latencyP95: "p95 latency",
  requestRate: "Request rate",
  baseline: "Baseline",
  anomalyWindow: "Anomaly window",
  endpoint: "Endpoint",
  callers: "Callers",
  dependencies: "Dependencies",
  recentChanges: "Recent changes",
  errorLogs: "Warning and error logs",
  failingTraces: "Failing traces",
  exemplars: "Exemplars",
  rootCause: "Root cause",
  mitigate: "Mitigate",
  blastRadius: "Blast radius",
} as const;

export const PHASES: { id: Phase; label: string; hint: string }[] = [
  { id: "detect", label: "Detect", hint: "Confirm the alert is real and who is on it." },
  { id: "diagnose", label: "Diagnose", hint: "Find what changed and where errors start." },
  { id: "mitigate", label: "Mitigate", hint: "Stop the impact with the safest action." },
  { id: "review", label: "Review", hint: "Write down what happened and what to fix." },
];

export const ROLE_LABELS: Record<string, string> = {
  incident_commander: "Incident commander",
  responder: "Responder",
  communications: "Communications",
};

export const KIND_LABELS: Record<string, string> = {
  alert: "Alert",
  action: "Action",
  note: "Note",
  role: "Role",
  phase: "Phase",
  change: "Change",
  root_cause: "Root cause",
  follow_up: "Follow-up",
};
