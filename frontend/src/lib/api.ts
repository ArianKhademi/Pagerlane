import type {
  ActionPreview, ActionRequest, Alert, AuditEntry, Flag, FocusResult, Incident, IncidentView, Meta,
  RoleAssignment, ReviewFacts, Scenario, Assignment, StudySession, TimelineEvent, Trace,
} from "./types";

export class ApiError extends Error {
  status: number;
  hint?: string;
  body: unknown;
  constructor(status: number, message: string, hint?: string, body?: unknown) {
    super(message);
    this.status = status;
    this.hint = hint;
    this.body = body;
  }
}

const USER_KEY = "pagerlane.user";

export function getUser(): string {
  return localStorage.getItem(USER_KEY) ?? "";
}

export function setUser(name: string) {
  localStorage.setItem(USER_KEY, name.trim());
  window.dispatchEvent(new Event("pagerlane:user"));
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  const user = getUser();
  if (user) headers["X-Pagerlane-User"] = user;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch {
    throw new ApiError(0, "Pagerlane's server is unreachable.", "Check that the backend is running, then retry.");
  }
  const text = await res.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = text;
  }
  if (!res.ok) {
    const d = (data ?? {}) as { error?: string; hint?: string };
    throw new ApiError(res.status, d.error ?? `HTTP ${res.status}`, d.hint, data);
  }
  return data as T;
}

export const api = {
  meta: () => req<Meta>("GET", "/api/meta"),
  dsHealth: () => req<{ name: string; type: string; ok: boolean; error: string }[]>("GET", "/api/datasources/health"),
  alerts: () => req<Alert[]>("GET", "/api/alerts"),
  incidents: (status = "") => req<Incident[]>("GET", `/api/incidents${status ? `?status=${status}` : ""}`),
  openIncident: (fingerprint: string) => req<Incident>("POST", "/api/incidents", { fingerprint }),
  incident: (id: number) => req<IncidentView>("GET", `/api/incidents/${id}`),
  summary: (id: number) => req<{ incident: Incident; roles: RoleAssignment[] | null; viewers: string[] }>("GET", `/api/incidents/${id}/summary`),
  focus: (id: number, start: Date, end: Date, service?: string) =>
    req<FocusResult>("GET", `/api/incidents/${id}/focus?start=${start.toISOString()}&end=${end.toISOString()}${service ? `&service=${encodeURIComponent(service)}` : ""}`),
  timeline: (id: number) => req<TimelineEvent[]>("GET", `/api/incidents/${id}/timeline`),
  note: (id: number, text: string, follow_up: boolean) => req<TimelineEvent>("POST", `/api/incidents/${id}/notes`, { text, follow_up }),
  assignRole: (id: number, role: string, holder: string) => req<RoleAssignment[]>("POST", `/api/incidents/${id}/roles`, { role, holder }),
  handoff: (id: number, role: string, to: string, note: string) => req<RoleAssignment[]>("POST", `/api/incidents/${id}/handoff`, { role, to, note }),
  phase: (id: number, phase: string) => req<Incident>("POST", `/api/incidents/${id}/phase`, { phase }),
  rootCause: (id: number, text: string, study_session_id?: number) =>
    req<{ incident: Incident; study_session?: StudySession; study_error?: string }>("POST", `/api/incidents/${id}/root-cause`, { text, study_session_id }),
  flags: (id: number) => req<{ flags: Flag[]; available: boolean }>("GET", `/api/incidents/${id}/flags`),
  trace: (traceId: string) => req<Trace>("GET", `/api/traces/${encodeURIComponent(traceId)}`),
  preview: (r: ActionRequest) => req<ActionPreview>("POST", "/api/actions/preview", r),
  execute: (r: ActionRequest, token: string) => req<{ preview: ActionPreview; audit: AuditEntry; incident: Incident; detail: Record<string, unknown> }>("POST", "/api/actions/execute", { ...r, token }),
  audit: (incidentId?: number) => req<{ entries: AuditEntry[]; chain_ok?: boolean; first_bad_id?: number }>("GET", `/api/audit${incidentId ? `?incident_id=${incidentId}` : ""}`),
  review: (id: number, regenerate = false) => req<{ review: { markdown: string; updated_at: string; updated_by: string }; saved: boolean; facts: ReviewFacts }>("GET", `/api/incidents/${id}/review${regenerate ? "?regenerate=1" : ""}`),
  saveReview: (id: number, markdown: string) => req<{ ok: boolean }>("PUT", `/api/incidents/${id}/review`, { markdown }),
  studyPlan: () => req<{ enabled: boolean; scenarios?: Scenario[]; schedule?: Assignment[] }>("GET", "/api/study/plan"),
  studySessions: () => req<StudySession[]>("GET", "/api/study/sessions"),
  createStudySession: (s: { participant: string; scenario: string; tool: string; task_position: number }) => req<StudySession>("POST", "/api/study/sessions", s),
  studySession: (id: number) => req<StudySession>("GET", `/api/study/sessions/${id}`),
  startStudySession: (id: number, incident_id?: number) => req<StudySession>("POST", `/api/study/sessions/${id}/start`, { incident_id }),
  submitStudySession: (id: number, answer: string) => req<StudySession>("POST", `/api/study/sessions/${id}/submit`, { answer }),
};

// The study harness arms a session in this browser; the incident page starts
// and submits it.
const STUDY_KEY = "pagerlane.study.active";
export const activeStudy = {
  get: (): number | null => {
    const v = localStorage.getItem(STUDY_KEY);
    return v ? Number(v) : null;
  },
  set: (id: number) => localStorage.setItem(STUDY_KEY, String(id)),
  clear: () => localStorage.removeItem(STUDY_KEY),
};
