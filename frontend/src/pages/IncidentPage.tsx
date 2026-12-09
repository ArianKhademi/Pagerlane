import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { activeStudy, api, ApiError } from "../lib/api";
import { useIncidentEvents, useLoad, useNow, useShortcuts, useUser, type LiveEvent } from "../lib/hooks";
import { dateTime, duration, ms, pct, rate, time } from "../lib/format";
import { PHASES, TERMS } from "../lib/terms";
import type { FocusResult, Incident, IncidentView, LogGroup, Meta, RoleAssignment, Section, TimelineEvent, TraceSummary } from "../lib/types";
import { LineChart } from "../components/LineChart";
import { Actions } from "../components/Actions";
import { Roles } from "../components/Roles";
import { Timeline } from "../components/Timeline";
import { TraceView } from "../components/TraceView";
import { Badge, Dialog, Disclosure, ErrorState, StateBox, severityTone } from "../components/ui";

// Alert-signal values have no fixed unit (cores, messages, ratios).
function sigFmt(x: number) {
  if (x === 0) return "0";
  const a = Math.abs(x);
  return a >= 100 ? x.toFixed(0) : a >= 1 ? x.toFixed(1) : x.toPrecision(2);
}

// Formats for configured charts, by their unit.
function unitFmt(unit: string): (x: number) => string {
  switch (unit) {
    case "ratio": return (x) => pct(x, 1);
    case "ms": return ms;
    case "seconds": return (x) => (x >= 120 ? `${(x / 60).toFixed(1)} min` : `${sigFmt(x)} s`);
    case "per_second": return (x) => `${sigFmt(x)}/s`;
    case "bytes": return (x) => (x >= 1 << 30 ? `${(x / (1 << 30)).toFixed(1)} GiB` : `${(x / (1 << 20)).toFixed(0)} MiB`);
    default: return sigFmt;
  }
}

function plural(n: number, word: string) {
  return `${n} ${word}${n === 1 ? "" : "s"}`;
}

type SectionId = "impact" | "state" | "changes" | "logs" | "traces";

function SectionState({ s, what }: { s?: Section; what: string }) {
  if (!s) return null;
  if (!s.ok) return <StateBox kind="error" title={`Could not load ${what}`}><p>{s.error}</p>{s.hint && <p className="mt-1">{s.hint}</p>}</StateBox>;
  if (s.empty) return <StateBox kind="empty" title={`No ${what}`}>{s.hint}</StateBox>;
  return null;
}

function Tile({ label, value, baseline, sub, tone, testid }: { label: string; value: string; baseline?: string; sub?: string; tone?: "critical" | "neutral"; testid?: string }) {
  return (
    <div className="card p-3" data-testid={testid}>
      <div className="muted text-xs font-medium">{label}</div>
      <div className="num mt-1 text-2xl font-semibold" style={{ color: tone === "critical" ? "var(--critical)" : undefined }}>{value}</div>
      {baseline && <div className="muted num text-xs">{TERMS.baseline}: {baseline}</div>}
      {sub && <div className="muted num text-xs">{sub}</div>}
    </div>
  );
}

function LogGroups({ groups, onTrace }: { groups: LogGroup[]; onTrace: (id: string) => void }) {
  return (
    <ol className="space-y-2">
      {groups.map((g, i) => (
        <li key={i} className="rounded-md border p-2 text-sm" style={{ borderColor: "var(--line)" }}>
          <div className="flex flex-wrap items-center gap-2">
            <span className="num font-semibold">{g.count}×</span>
            <Badge tone="critical">{g.severity_text || "ERROR"}</Badge>
            <span className="muted text-xs">{g["service.name"]} · {time(g.first_seen)}–{time(g.last_seen)}</span>
          </div>
          <p className="mono mt-1 break-words text-xs">{g.pattern}</p>
          <details className="mt-1 text-xs">
            <summary className="muted cursor-pointer">Latest line and traces</summary>
            <p className="mono mt-1 break-words">{g.sample.body}</p>
            {g.sample.exception && <p className="mono mt-1 break-words" data-testid="log-exception">exception: {g.sample.exception}</p>}
            <div className="mt-1 flex flex-wrap gap-2">
              {(g.trace_ids ?? []).map((t) => <button key={t} className="mono underline" onClick={() => onTrace(t)}>trace {t.slice(0, 8)}…</button>)}
            </div>
          </details>
        </li>
      ))}
    </ol>
  );
}

function Traces({ traces, onTrace }: { traces: TraceSummary[]; onTrace: (id: string) => void }) {
  return (
    <table className="w-full text-sm">
      <caption className="sr-only">Failing traces</caption>
      <thead className="muted text-left text-xs"><tr><th className="py-1">Start</th><th>Root span</th><th className="text-right">Duration</th><th></th></tr></thead>
      <tbody>
        {traces.map((t) => (
          <tr key={t.trace_id} className="border-t" style={{ borderColor: "var(--line)" }}>
            <td className="num py-1">{time(t.start)}</td>
            <td><span className="muted">{t.root_service_name}</span> <span className="mono">{t.root_span_name}</span></td>
            <td className="num text-right">{ms(t.duration_ms)}</td>
            <td className="text-right"><button className="underline" onClick={() => onTrace(t.trace_id)} data-testid="open-trace">Open</button></td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function IncidentPage({ meta }: { meta?: Meta }) {
  const id = Number(useParams().id);
  const me = useUser();
  const nav = useNavigate();
  const now = useNow(1000);
  const view = useLoad(() => api.incident(id), [id]);
  const [incident, setIncident] = useState<Incident>();
  const [timeline, setTimeline] = useState<TimelineEvent[]>([]);
  const [roles, setRoles] = useState<RoleAssignment[]>([]);
  const [viewers, setViewers] = useState<string[]>([]);
  const [open, setOpen] = useState<Record<SectionId, boolean>>({ impact: true, state: true, changes: false, logs: false, traces: false });
  const [focus, setFocus] = useState<{ start: Date; end: Date } | null>(null);
  const [focusData, setFocusData] = useState<{ data?: FocusResult; error?: ApiError; loading: boolean }>({ loading: false });
  const [trace, setTrace] = useState<string | null>(null);
  const [dialog, setDialog] = useState<"rootcause" | "mitigate" | "help" | null>(null);
  const [rc, setRc] = useState("");
  const [rcErr, setRcErr] = useState<string>();
  const [studyNote, setStudyNote] = useState<string>();
  const noteRef = useRef<HTMLTextAreaElement>(null);

  const v: IncidentView | undefined = view.data;
  useEffect(() => {
    if (!v) return;
    setIncident(v.incident);
    setTimeline(v.timeline ?? []);
    setRoles(v.roles ?? []);
  }, [v]);

  // Study harness: the timer starts when the participant opens the incident.
  useEffect(() => {
    const sid = activeStudy.get();
    if (!sid) return;
    api.studySession(sid).then((s) => {
      if (s.tool === "pagerlane" && !s.submitted_at) {
        void api.startStudySession(sid, id);
        setStudyNote(`Study task ${s.task_position} for ${s.participant} is running. Submit your root cause when you are confident.`);
      }
    }, () => activeStudy.clear());
  }, [id]);

  const onEvent = useCallback((e: LiveEvent) => {
    if (e.type === "timeline") {
      const ev = e.payload as TimelineEvent;
      setTimeline((t) => (t.some((x) => x.id === ev.id) ? t : [...t, ev]));
    } else if (e.type === "incident") setIncident(e.payload as Incident);
    else if (e.type === "roles") setRoles((e.payload as RoleAssignment[]) ?? []);
    else if (e.type === "presence") setViewers((e.payload as string[]) ?? []);
  }, []);
  const live = useIncidentEvents(id, me || "anonymous", onEvent);

  const step = v ? v.window.step_ns / 1e6 : 60000;
  const selectAt = useCallback((t: Date) => {
    const half = Math.max(step * 2, 60000);
    setFocus({ start: new Date(t.getTime() - half), end: new Date(t.getTime() + half) });
  }, [step]);

  useEffect(() => {
    if (!focus) return;
    let alive = true;
    setFocusData({ loading: true });
    api.focus(id, focus.start, focus.end).then(
      (data) => alive && setFocusData({ data, loading: false }),
      (error) => alive && setFocusData({ error, loading: false }),
    );
    document.getElementById("focus")?.scrollIntoView({ behavior: "smooth", block: "start" });
    return () => { alive = false; };
  }, [focus, id]);

  const toggle = (s: SectionId) => setOpen((o) => ({ ...o, [s]: !o[s] }));
  const openAndJump = (s: SectionId) => {
    setOpen((o) => ({ ...o, [s]: true }));
    setTimeout(() => document.getElementById(s)?.querySelector("button")?.focus(), 0);
  };

  useShortcuts([
    { key: "?", handler: () => setDialog("help") },
    { key: "r", handler: () => setDialog("rootcause") },
    { key: "m", handler: () => setDialog("mitigate") },
    { key: "n", handler: () => noteRef.current?.focus() },
    { key: "i", handler: () => openAndJump("impact") },
    { key: "s", handler: () => openAndJump("state") },
    { key: "c", handler: () => openAndJump("changes") },
    { key: "l", handler: () => openAndJump("logs") },
    { key: "t", handler: () => openAndJump("traces") },
    { key: "v", handler: () => nav(`/incidents/${id}/review`) },
    { key: "Escape", handler: () => setFocus(null) },
  ]);

  // The backend picks the lead: only a change on this service or a
  // dependency in its failing traces, shortly before the anomaly. It never
  // falls back to an unrelated change.
  const topChange = v?.lead?.change ?? undefined;

  const submitRootCause = async () => {
    setRcErr(undefined);
    try {
      const sid = activeStudy.get() ?? undefined;
      const r = await api.rootCause(id, rc, sid);
      setIncident(r.incident);
      if (r.study_session) {
        activeStudy.clear();
        setStudyNote(`Answer recorded for the study. Please tell the facilitator you are done.`);
      }
      setDialog(null);
    } catch (e) {
      setRcErr((e as ApiError).message);
    }
  };

  if (view.error && !v) {
    return (
      <div className="mx-auto max-w-3xl p-6">
        <ErrorState error={view.error} what="this incident" onRetry={view.reload} />
        <p className="mt-3"><Link className="underline" to="/">Back to alerts</Link></p>
      </div>
    );
  }
  if (!v || !incident) return <div className="mx-auto max-w-3xl p-6"><StateBox kind="loading" title="Loading the incident…">Pagerlane is querying metrics, traces and logs for the anomaly window.</StateBox></div>;

  const w = v.window;
  const phaseIdx = PHASES.findIndex((p) => p.id === incident.phase);
  const errUp = (v.error_ratio.current ?? 0) > (w.threshold || 0.01);
  const anomalyMs = new Date(w.anomaly_end).getTime() - new Date(w.anomaly_start).getTime();

  return (
    <div className="mx-auto max-w-[1400px] px-4 pb-16">
      {studyNote && <p role="status" className="mt-3 rounded-md p-2 text-sm" style={{ background: "var(--warning-bg)", color: "var(--warning)" }}>▲ {studyNote}</p>}
      <header className="py-4">
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge tone={severityTone(incident.severity)}>{incident.severity || "no severity"}</Badge>
          <span className="muted">Incident #{incident.id}</span>
          <span className="muted">·</span>
          <span className="mono">{TERMS.serviceName}={incident.service_name || "unknown"}</span>
          <span className="muted">·</span>
          <span className="num">Alert firing since {time(incident.alert_starts_at)} ({duration(now - new Date(incident.alert_starts_at).getTime())} ago)</span>
          <span className="ml-auto text-xs" aria-live="polite">{live === "live" ? <Badge tone="good">live</Badge> : live === "offline" ? <Badge tone="warning">reconnecting</Badge> : <Badge tone="neutral">connecting</Badge>}</span>
        </div>
        <h1 className="mt-1 text-2xl font-semibold" data-testid="incident-title">{incident.title}</h1>
        <nav aria-label="Responder flow" className="mt-3">
          <ol className="flex flex-wrap gap-2">
            {PHASES.map((p, i) => (
              <li key={p.id} aria-current={i === phaseIdx ? "step" : undefined}
                className="flex items-center gap-2 rounded-md border px-3 py-1.5 text-sm"
                style={{ borderColor: i === phaseIdx ? "var(--accent)" : "var(--line)", background: i === phaseIdx ? "var(--surface)" : "transparent", opacity: i > phaseIdx ? 0.7 : 1 }}
                title={p.hint}>
                <span aria-hidden>{i < phaseIdx ? "✓" : `${i + 1}`}</span>
                <span className={i === phaseIdx ? "font-semibold" : ""}>{p.label}</span>
                {i === phaseIdx && <span className="sr-only">(current phase)</span>}
              </li>
            ))}
          </ol>
          <p className="muted mt-1 text-sm">{PHASES[phaseIdx]?.hint}</p>
        </nav>
        <div className="mt-3 flex flex-wrap gap-2">
          <button className="btn btn-primary" onClick={() => setDialog("rootcause")}>{incident.root_cause ? "Update root cause" : "Submit root cause"} <kbd>r</kbd></button>
          <button className="btn" onClick={() => setDialog("mitigate")}>Mitigate <kbd>m</kbd></button>
          <Link className="btn" to={`/incidents/${id}/review`}>Review <kbd>v</kbd></Link>
          <button className="btn" onClick={() => setDialog("help")}>Shortcuts <kbd>?</kbd></button>
        </div>
        {incident.root_cause && <p className="mt-2 text-sm"><Badge tone="good">Root cause</Badge> <span data-testid="root-cause">{incident.root_cause}</span> <span className="muted">— {incident.root_cause_by}, {time(incident.diagnosed_at)}</span></p>}
      </header>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_360px]">
        <main className="min-w-0 space-y-4">
          {/* Summary first */}
          <section aria-labelledby="summary-h">
            <h2 id="summary-h" className="sr-only">Summary</h2>
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
              <Tile testid="tile-error" label={`${TERMS.errorRatio} (anomaly window)`} value={pct(v.error_ratio.current)} baseline={pct(v.error_ratio.baseline)} tone={errUp ? "critical" : "neutral"} />
              <Tile label={`${TERMS.latencyP95} (anomaly window)`} value={ms(v.latency_p95_ms.current)} baseline={ms(v.latency_p95_ms.baseline)} />
              <Tile label={TERMS.requestRate} value={rate(v.request_rate.current)} baseline={rate(v.request_rate.baseline)} />
              <Tile label="Affected" value={plural((v.endpoints ?? []).filter((e) => (e.error_ratio ?? 0) > w.threshold).length, "endpoint")} sub={`${plural((v.affected_services ?? []).length, "other service")} in failing traces`} />
            </div>
            {v.scope && <p className="muted mt-2 text-xs" data-testid="scope">Tiles and charts show the alert's endpoint <code className="mono">span_name={v.scope}</code>; Impact lists every endpoint of {incident.service_name}.</p>}
            <div className="card mt-3 p-3 text-sm" data-testid="leads">
              <p>
                <strong>{TERMS.anomalyWindow}:</strong> <span className="num">{time(w.anomaly_start)} – {time(w.anomaly_end)}</span> ({duration(anomalyMs)}).{" "}
                <span className="muted">{w.anomaly_source === "metric" ? `Start found where the error ratio crossed ${pct(w.threshold)} (baseline ${pct(w.baseline)}).` : w.anomaly_source === "signal" ? "Start found where the alert rule's own condition began to hold, before it fired." : "No clear start in the error ratio; using the alert start minus the rule's rate window."}</span>
              </p>
              {v.alert_signal && (v.alert_signal.points ?? []).length > 0 && <p className="mt-1"><strong>Alert signal:</strong> <span className="num">{sigFmt((v.alert_signal.points ?? [])[(v.alert_signal.points ?? []).length - 1].v)}</span> now, fires when {v.alert_signal.op} <span className="num">{sigFmt(v.alert_signal.threshold)}</span> (chart under System state).</p>}
              <p className="mt-1" data-testid="lead-change"><strong>Change just before:</strong> {topChange ? <span>{topChange.summary} <span className="muted">({dateTime(topChange.at)}{topChange.service_name ? `, ${topChange.service_name}` : ""})</span></span> : <span>{v.lead?.note ?? "No flag flip or deploy before the anomaly."}</span>}</p>
              <p className="mt-1"><strong>Top error log:</strong> {v.log_groups?.[0] ? <span className="mono text-xs">{v.log_groups[0].count}× {v.log_groups[0].pattern}</span> : <span className="muted">none in the anomaly window.</span>}</p>
            </div>
          </section>

          <Disclosure id="impact" title="Impact" shortcut="i" open={open.impact} onToggle={() => toggle("impact")}
            summary={`${plural((v.endpoints ?? []).length, "endpoint")}, ${plural((v.affected_services ?? []).length, "service")} in failing traces`}>
            <SectionState s={v.sections.endpoints} what="per-endpoint metrics" />
            {!!v.endpoints?.length && (
              <div className="overflow-x-auto">
                <table className="num w-full text-sm">
                  <caption className="muted mb-1 text-left text-xs">Anomaly window vs {TERMS.baseline.toLowerCase()} (before the anomaly), worst first.</caption>
                  <thead className="muted text-left text-xs"><tr><th className="py-1">{TERMS.endpoint}</th><th>{TERMS.errorRatio}</th><th>{TERMS.baseline}</th><th>{TERMS.latencyP95}</th><th>{TERMS.baseline}</th><th>{TERMS.requestRate}</th></tr></thead>
                  <tbody>
                    {v.endpoints.map((e) => (
                      <tr key={e.name} className="border-t" style={{ borderColor: "var(--line)" }}>
                        <td className="mono py-1 pr-2">{e.name}</td>
                        <td style={{ color: (e.error_ratio ?? 0) > w.threshold ? "var(--critical)" : undefined }}>{(e.error_ratio ?? 0) > w.threshold ? "● " : ""}{pct(e.error_ratio)}</td>
                        <td className="muted">{pct(e.baseline_error_ratio)}</td>
                        <td>{ms(e.p95_ms)}</td>
                        <td className="muted">{ms(e.baseline_p95_ms)}</td>
                        <td>{rate(e.request_rate)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            <h3 className="mt-4 mb-1 text-sm font-semibold">Services in failing traces</h3>
            <SectionState s={v.sections.affected_services} what="affected services" />
            {!!v.affected_services?.length && (
              <ul className="grid gap-2 sm:grid-cols-2">
                {v.affected_services.map((a) => (
                  <li key={a.service_name + a.relation} className="rounded-md border p-2 text-sm" style={{ borderColor: "var(--line)" }}>
                    <span className="font-semibold">{a.service_name}</span> <Badge tone={a.relation === "caller" ? "info" : "neutral"}>{a.relation === "caller" ? "caller" : "dependency"}</Badge>
                    <div className="muted num text-xs">{a.error_spans} error spans of {a.spans}, in {a.traces} sampled traces</div>
                  </li>
                ))}
              </ul>
            )}
          </Disclosure>

          <Disclosure id="state" title="System state" shortcut="s" open={open.state} onToggle={() => toggle("state")}
            summary="Click any point to see the traces and logs at that moment">
            <SectionState s={v.sections.metrics} what="metrics" />
            {v.alert_signal && (
              <div className="mb-4">
                <LineChart id="c-sig" title={`Alert signal (${incident.alertname})`} points={v.alert_signal.points} fmt={sigFmt} tickFmt={sigFmt} start={w.start} end={w.end}
                  anomalyStart={w.anomaly_start} anomalyEnd={w.anomaly_end} baseline={v.alert_signal.threshold} baselineLabel={`Fires when ${v.alert_signal.op}`} selected={focus} onSelect={selectAt} />
                <p className="muted mt-1 text-xs">The rule's own query: <code className="mono break-all">{v.alert_signal.expr}</code></p>
              </div>
            )}
            {!!v.charts?.length && (
              <div className="mb-4 grid gap-4 xl:grid-cols-2" data-testid="config-charts">
                {v.charts.map((c, i) => (
                  <div key={c.title}>
                    <LineChart id={`c-x${i}`} title={c.title} points={c.points} fmt={unitFmt(c.unit)} tickFmt={unitFmt(c.unit)} start={w.start} end={w.end}
                      anomalyStart={w.anomaly_start} anomalyEnd={w.anomaly_end} selected={focus} onSelect={selectAt} />
                    {c.error ? <p className="mt-1 text-xs" style={{ color: "var(--critical)" }}>Could not load: {c.error}</p>
                      : <p className="muted mt-1 text-xs">Query: <code className="mono break-all">{c.query}</code></p>}
                  </div>
                ))}
              </div>
            )}
            <div className="grid gap-4 xl:grid-cols-2">
              <LineChart id="c-err" title={TERMS.errorRatio} points={v.series.error_ratio} fmt={(x) => pct(x, 1)} tickFmt={(x) => pct(x, x !== 0 && x < 0.1 ? 1 : 0)} start={w.start} end={w.end}
                anomalyStart={w.anomaly_start} anomalyEnd={w.anomaly_end} baseline={v.error_ratio.baseline} selected={focus} onSelect={selectAt} />
              <LineChart id="c-lat" title={TERMS.latencyP95} points={v.series.latency_p95} fmt={ms} start={w.start} end={w.end}
                anomalyStart={w.anomaly_start} anomalyEnd={w.anomaly_end} baseline={v.latency_p95_ms.baseline} selected={focus} onSelect={selectAt} />
              <LineChart id="c-rate" title={TERMS.requestRate} points={v.series.request_rate} fmt={rate} tickFmt={(x) => `${x % 1 ? x.toPrecision(2) : x}/s`} start={w.start} end={w.end}
                anomalyStart={w.anomaly_start} anomalyEnd={w.anomaly_end} baseline={v.request_rate.baseline} selected={focus} onSelect={selectAt} />
            </div>
          </Disclosure>

          {focus && (
            <section id="focus" className="card p-4" aria-labelledby="focus-h" style={{ borderColor: "var(--accent)" }}>
              <div className="flex items-center justify-between">
                <h2 id="focus-h" className="font-semibold">Traces and logs, <span className="num">{time(focus.start.toISOString())}–{time(focus.end.toISOString())}</span></h2>
                <button className="btn" onClick={() => setFocus(null)}>Close <kbd>Esc</kbd></button>
              </div>
              {focusData.loading && <StateBox kind="loading" title="Loading this window…" />}
              {focusData.error && <ErrorState error={focusData.error} what="traces and logs for this window" />}
              {focusData.data && (
                <div className="mt-3 grid gap-4 xl:grid-cols-2">
                  <div>
                    <h3 className="mb-1 text-sm font-semibold">{TERMS.failingTraces}</h3>
                    <SectionState s={focusData.data.sections.traces} what="failing traces" />
                    {!!focusData.data.traces?.length && <Traces traces={focusData.data.traces} onTrace={setTrace} />}
                    {!!focusData.data.exemplars?.length && (
                      <p className="muted mt-2 text-xs">{TERMS.exemplars}: {focusData.data.exemplars.slice(0, 5).map((e) => <button key={e.trace_id + e.t} className="mono mr-2 underline" onClick={() => setTrace(e.trace_id)}>{ms(e.value)}</button>)}</p>
                    )}
                  </div>
                  <div>
                    <h3 className="mb-1 text-sm font-semibold">{TERMS.errorLogs}</h3>
                    <SectionState s={focusData.data.sections.logs} what="warning and error logs" />
                    {!!focusData.data.log_groups?.length && <LogGroups groups={focusData.data.log_groups} onTrace={setTrace} />}
                  </div>
                </div>
              )}
            </section>
          )}

          <Disclosure id="changes" title={TERMS.recentChanges} shortcut="c" open={open.changes} onToggle={() => toggle("changes")}
            summary={`${(v.changes ?? []).length} flag flips or deploys`}>
            <SectionState s={v.sections.changes} what="recent changes" />
            {!!v.changes?.length && (
              <ol className="space-y-1 text-sm">
                {[...v.changes].reverse().map((c) => (
                  <li key={c.id} className="flex gap-2">
                    <span className="num muted">{dateTime(c.at)}</span>
                    <Badge tone="warning">{c.kind === "flag" ? "flag" : "deploy"}</Badge>
                    <span>{c.summary}</span>
                    <span className="muted text-xs">via {c.source}</span>
                  </li>
                ))}
              </ol>
            )}
          </Disclosure>

          <Disclosure id="logs" title={TERMS.errorLogs} shortcut="l" open={open.logs} onToggle={() => toggle("logs")}
            summary={v.log_groups?.length ? `${v.log_groups.length} message ${v.log_groups.length === 1 ? "pattern" : "patterns"}, grouped` : "none in the anomaly window"}>
            <SectionState s={v.sections.logs} what="warning and error logs" />
            {!!v.log_groups?.length && <LogGroups groups={v.log_groups} onTrace={setTrace} />}
          </Disclosure>

          <Disclosure id="traces" title={TERMS.failingTraces} shortcut="t" open={open.traces} onToggle={() => toggle("traces")}
            summary={`${plural((v.traces ?? []).length, "failing trace")}, ${plural((v.exemplars ?? []).length, "exemplar")}`}>
            <SectionState s={v.sections.traces} what="failing traces" />
            {!!v.traces?.length && <Traces traces={v.traces} onTrace={setTrace} />}
            {!!v.exemplars?.length && (
              <div className="mt-3">
                <h3 className="text-sm font-semibold">{TERMS.exemplars} <span className="muted font-normal">(slowest requests linked from metrics)</span></h3>
                <ul className="mt-1 flex flex-wrap gap-2 text-xs">
                  {v.exemplars.slice(0, 10).map((e) => <li key={e.trace_id + e.t}><button className="mono underline" onClick={() => setTrace(e.trace_id)}>{ms(e.value)} · {time(e.t)}</button></li>)}
                </ul>
              </div>
            )}
          </Disclosure>
          <p className="muted text-xs">View assembled in {v.build_duration_ms} ms at {time(v.generated_at)}. <button className="underline" onClick={view.reload}>Refresh</button></p>
        </main>

        <aside className="space-y-4 lg:sticky lg:top-4 lg:max-h-[calc(100vh-2rem)] lg:self-start">
          <Roles incidentId={id} roles={roles} me={me} viewers={viewers} />
          <div className="flex max-h-[70vh] min-h-[320px] flex-col">
            <Timeline incidentId={id} events={timeline} noteRef={noteRef} />
          </div>
        </aside>
      </div>

      {trace && (
        <Dialog title={`Trace ${trace.slice(0, 16)}…`} onClose={() => setTrace(null)} wide>
          <TraceView traceId={trace} service={incident.service_name} />
          {meta?.links.traces && <p className="mt-2 text-xs"><a className="underline" href={meta.links.traces.replace("{trace_id}", trace)} target="_blank" rel="noreferrer">Open in the trace UI</a></p>}
        </Dialog>
      )}
      {dialog === "rootcause" && (
        <Dialog title="Submit root cause" onClose={() => setDialog(null)}
          footer={<><button className="btn" onClick={() => setDialog(null)}>Cancel</button><button className="btn btn-primary" disabled={!rc.trim()} onClick={() => void submitRootCause()} data-testid="submit-root-cause">Submit</button></>}>
          <label htmlFor="rc" className="mb-1 block text-sm">What caused this? Name the service, the change and the evidence.</label>
          <textarea id="rc" className="input" rows={4} value={rc} onChange={(e) => setRc(e.target.value)} placeholder="e.g. paymentFailure flag set to 50% at 12:01; payment Charge errors in traces and logs" />
          {!me && <p className="mt-2 text-sm" style={{ color: "var(--warning)" }}>▲ Enter your name in the top bar first.</p>}
          {rcErr && <p role="alert" className="mt-2 text-sm" style={{ color: "var(--critical)" }}>{rcErr}</p>}
        </Dialog>
      )}
      {dialog === "mitigate" && (
        <Dialog title="Mitigate" onClose={() => setDialog(null)} wide>
          <Actions incident={incident} meta={meta} me={me} onDone={view.reload} />
        </Dialog>
      )}
      {dialog === "help" && (
        <Dialog title="Keyboard shortcuts" onClose={() => setDialog(null)}>
          <table className="w-full text-sm">
            <tbody>
              {[["r", "Submit root cause"], ["m", "Mitigate"], ["n", "Write a note"], ["i / s / c / l / t", "Impact, System state, Recent changes, Warning and error logs, Failing traces"], ["v", "Go to the review"], ["Esc", "Close dialog or focused window"], ["?", "This help"]].map(([k, d]) => (
                <tr key={k} className="border-t" style={{ borderColor: "var(--line)" }}><td className="py-1 pr-4"><kbd>{k}</kbd></td><td>{d}</td></tr>
              ))}
            </tbody>
          </table>
        </Dialog>
      )}
    </div>
  );
}
