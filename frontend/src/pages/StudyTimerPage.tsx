import { useState } from "react";
import { useParams } from "react-router-dom";
import { api, ApiError } from "../lib/api";
import { useLoad, useNow } from "../lib/hooks";
import { duration } from "../lib/format";
import type { Meta } from "../lib/types";
import { ErrorState, StateBox } from "../components/ui";

// StudyTimerPage is the baseline condition's timer: no Pagerlane features,
// just Start, a link to Grafana, and Submit. Times are taken on the server.
export function StudyTimerPage({ meta }: { meta?: Meta }) {
  const sid = Number(useParams().sid);
  const s = useLoad(() => api.studySession(sid), [sid]);
  const now = useNow(500);
  const [answer, setAnswer] = useState("");
  const [err, setErr] = useState<ApiError>();

  const start = async () => {
    try { await api.startStudySession(sid); s.reload(); } catch (e) { setErr(e as ApiError); }
  };
  const submit = async () => {
    try { await api.submitStudySession(sid, answer); s.reload(); } catch (e) { setErr(e as ApiError); }
  };

  if (s.error) return <div className="mx-auto max-w-xl p-6"><ErrorState error={s.error} what="this study task" /></div>;
  if (!s.data) return <div className="mx-auto max-w-xl p-6"><StateBox kind="loading" title="Loading…" /></div>;
  const d = s.data;
  return (
    <main className="mx-auto max-w-xl p-6">
      <h1 className="text-2xl font-semibold">Diagnosis task {d.task_position}</h1>
      <p className="muted mt-1">An alert is firing. Use Grafana to find the root cause. Press Start when you begin.</p>
      {err && <div className="mt-3"><ErrorState error={err} what="the timer" /></div>}
      {!d.started_at && <button className="btn btn-primary mt-6 !px-6 !py-3 text-lg" onClick={() => void start()} data-testid="timer-start">Start</button>}
      {d.started_at && !d.submitted_at && (
        <div className="mt-6">
          <p className="num text-3xl font-semibold" aria-live="off">{duration(now - new Date(d.started_at).getTime())}</p>
          {meta?.links.grafana && <p className="mt-2"><a className="underline" href={meta.links.grafana} target="_blank" rel="noreferrer">Open Grafana</a></p>}
          <label htmlFor="ans" className="mt-6 mb-1 block font-medium">Root cause</label>
          <textarea id="ans" className="input" rows={4} value={answer} onChange={(e) => setAnswer(e.target.value)} />
          <button className="btn btn-primary mt-3" disabled={!answer.trim()} onClick={() => void submit()} data-testid="timer-submit">Submit answer</button>
        </div>
      )}
      {d.submitted_at && <p role="status" className="mt-6 text-lg" style={{ color: "var(--good)" }}>✓ Answer recorded. Please tell the facilitator you are done.</p>}
    </main>
  );
}
