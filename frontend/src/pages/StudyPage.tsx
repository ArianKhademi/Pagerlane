import { useState } from "react";
import { Link } from "react-router-dom";
import { activeStudy, api, ApiError } from "../lib/api";
import { useLoad } from "../lib/hooks";
import { dateTime } from "../lib/format";
import { Badge, ErrorState, StateBox } from "../components/ui";

// StudyPage is the facilitator's harness. See docs/study/README.md for the
// session script.
export function StudyPage() {
  const plan = useLoad(() => api.studyPlan(), []);
  const sessions = useLoad(() => api.studySessions(), []);
  const [participant, setParticipant] = useState("P1");
  const [err, setErr] = useState<ApiError>();
  const [armed, setArmed] = useState<string>();

  if (plan.error) return <div className="mx-auto max-w-3xl p-6"><ErrorState error={plan.error} what="the study plan" onRetry={plan.reload} /></div>;
  if (!plan.data) return <div className="mx-auto max-w-3xl p-6"><StateBox kind="loading" title="Loading the study plan…" /></div>;
  if (!plan.data.enabled) return <div className="mx-auto max-w-3xl p-6"><StateBox kind="empty" title="The study harness is off">Set study.enabled: true in pagerlane.yaml and restart Pagerlane.</StateBox></div>;

  const scen = new Map((plan.data.scenarios ?? []).map((s) => [s.id, s]));
  const people = [...new Set((plan.data.schedule ?? []).map((a) => a.participant))];
  const tasks = (plan.data.schedule ?? []).filter((a) => a.participant === participant);
  const done = (sessions.data ?? []).filter((s) => s.participant === participant);

  const arm = async (task_position: number, scenario: string, tool: string) => {
    setErr(undefined);
    try {
      const s = await api.createStudySession({ participant, scenario, tool, task_position });
      sessions.reload();
      if (tool === "pagerlane") {
        activeStudy.set(s.id);
        setArmed(`Task ${task_position} armed in this browser. The timer starts when the participant opens the incident from the Alerts page and stops when they submit a root cause.`);
      } else {
        activeStudy.clear();
        window.open(`/study/timer/${s.id}`, "_blank");
        setArmed(`Task ${task_position} armed. A timer page opened in a new tab: the participant presses Start, works in Grafana, then submits there.`);
      }
    } catch (e) {
      setErr(e as ApiError);
    }
  };

  return (
    <div className="mx-auto max-w-5xl px-4 py-6">
      <h1 className="text-2xl font-semibold">Usability study harness</h1>
      <p className="muted mt-1 text-sm">For the facilitator. Follow docs/study/README.md. Reset the environment between tasks with the scenario's reset command (docs/study/scenarios.md).</p>
      <div className="mt-4 flex items-center gap-2">
        <label htmlFor="pp" className="text-sm font-medium">Participant</label>
        <select id="pp" className="input !w-32" value={participant} onChange={(e) => setParticipant(e.target.value)}>
          {people.map((p) => <option key={p}>{p}</option>)}
        </select>
      </div>
      {err && <div className="mt-3"><ErrorState error={err} what="the session" /></div>}
      {armed && <p role="status" className="mt-3 rounded-md p-2 text-sm" style={{ background: "var(--good-bg)", color: "var(--good)" }}>✓ {armed}</p>}
      <table className="card mt-4 w-full text-sm">
        <caption className="muted p-2 text-left text-xs">Counterbalanced order (Williams Latin square). Do not reorder.</caption>
        <thead className="muted text-left text-xs"><tr><th className="p-2">Task</th><th>Scenario</th><th>Tool</th><th>Environment</th><th>Inject</th><th>Status</th><th></th></tr></thead>
        <tbody>
          {tasks.map((t) => {
            const s = scen.get(t.scenario);
            const sess = done.filter((d) => d.task_position === t.task_position).pop();
            return (
              <tr key={t.task_position} className="border-t" style={{ borderColor: "var(--line)" }}>
                <td className="p-2">{t.task_position}</td>
                <td>{t.scenario} · {s?.title}</td>
                <td><Badge tone={t.tool === "pagerlane" ? "info" : "neutral"}>{t.tool}</Badge></td>
                <td>{s?.environment}</td>
                <td><code className="mono text-xs">{s?.inject || `scripts/scenarios/inject.sh ${t.scenario}`}</code></td>
                <td>{sess?.submitted_at ? <Badge tone="good">done</Badge> : sess?.started_at ? <Badge tone="warning">running</Badge> : sess ? <Badge tone="neutral">armed</Badge> : "—"}</td>
                <td><button className="btn" onClick={() => {
                  // A second submitted attempt makes analyze_study.py stop; an
                  // abandoned one is reported as superseded.
                  if (sess?.submitted_at && !window.confirm(`Task ${t.task_position} is already done for ${participant}. Arm it again? Delete the attempt that does not count from the exported CSV before analysis.`)) return;
                  void arm(t.task_position, t.scenario, t.tool);
                }}>{sess ? "Arm again" : "Arm task"}</button></td>
              </tr>
            );
          })}
        </tbody>
      </table>

      <div className="mt-8 flex items-baseline justify-between">
        <h2 className="text-lg font-semibold">Recorded sessions</h2>
        <a className="btn" href="/api/study/sessions.csv" download>Export CSV</a>
      </div>
      <p className="muted text-xs">Grade the "correct" column in the exported CSV, then run <code className="mono">python3 scripts/analyze_study.py results.csv</code>.</p>
      {sessions.data && sessions.data.length === 0 && <StateBox kind="empty" title="No sessions recorded yet">Arm a task above to start.</StateBox>}
      {!!sessions.data?.length && (
        <table className="card mt-2 w-full text-sm">
          <thead className="muted text-left text-xs"><tr><th className="p-2">#</th><th>Participant</th><th>Task</th><th>Scenario</th><th>Tool</th><th>Started</th><th>Time to diagnosis</th><th>Answer</th></tr></thead>
          <tbody>
            {sessions.data.map((s) => (
              <tr key={s.id} className="border-t" style={{ borderColor: "var(--line)" }}>
                <td className="p-2">{s.id}</td><td>{s.participant}</td><td>{s.task_position}</td><td>{s.scenario}</td><td>{s.tool}</td>
                <td className="num">{dateTime(s.started_at)}</td>
                <td className="num">{s.duration_ms !== null ? `${(s.duration_ms / 1000).toFixed(1)} s` : "—"}</td>
                <td className="max-w-xs truncate">{s.answer}{s.incident_id ? <> · <Link className="underline" to={`/incidents/${s.incident_id}`}>#{s.incident_id}</Link></> : null}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
