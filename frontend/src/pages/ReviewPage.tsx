import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../lib/api";
import { useLoad, useUser } from "../lib/hooks";
import { Badge, ErrorState, StateBox } from "../components/ui";

function fmtNs(ns: number | null): string {
  if (ns === null) return "unknown";
  const s = Math.round(ns / 1e9);
  const m = Math.floor(s / 60);
  return m ? `${m}m ${s % 60}s` : `${s}s`;
}

export function ReviewPage() {
  const id = Number(useParams().id);
  const me = useUser();
  const r = useLoad(() => api.review(id), [id]);
  const summary = useLoad(() => api.summary(id), [id]);
  const [md, setMd] = useState("");
  const [msg, setMsg] = useState<string>();
  const [err, setErr] = useState<ApiError>();
  useEffect(() => {
    if (r.data) setMd(r.data.review.markdown);
  }, [r.data]);

  const save = async () => {
    setErr(undefined);
    try {
      await api.saveReview(id, md);
      setMsg("Saved.");
    } catch (e) {
      setErr(e as ApiError);
    }
  };
  const regenerate = async () => {
    if (!confirm("Replace the draft with a fresh one from the timeline? Your edits will be lost.")) return;
    const fresh = await api.review(id, true);
    setMd(fresh.review.markdown);
    setMsg("Regenerated from the timeline (not saved yet).");
  };
  const resolve = async () => {
    try {
      await api.phase(id, "review");
      summary.reload();
      setMsg("Incident resolved and moved to Review.");
    } catch (e) {
      setErr(e as ApiError);
    }
  };

  if (r.error) return <div className="mx-auto max-w-3xl p-6"><ErrorState error={r.error} what="the review" onRetry={r.reload} /></div>;
  if (!r.data) return <div className="mx-auto max-w-3xl p-6"><StateBox kind="loading" title="Building the review draft…" /></div>;
  const f = r.data.facts;
  const inc = summary.data?.incident;
  return (
    <div className="mx-auto max-w-5xl px-4 py-6">
      <p className="text-sm"><Link className="underline" to={`/incidents/${id}`}>← Incident #{id}</Link></p>
      <h1 className="mt-1 text-2xl font-semibold">Post-incident review</h1>
      {inc && inc.phase !== "review" && (
        <div className="card mt-3 flex flex-wrap items-center gap-3 p-3 text-sm">
          <Badge tone="warning">phase: {inc.phase}</Badge>
          <span>The incident is not resolved yet. Resolve it when impact is over; the draft keeps updating until you save edits.</span>
          <button className="btn" onClick={() => void resolve()} disabled={!me}>Resolve incident</button>
        </div>
      )}
      <dl className="mt-4 grid grid-cols-2 gap-3 md:grid-cols-4">
        {[["Detection time", fmtNs(f.detection_time_ns)], ["Time to diagnosis", fmtNs(f.time_to_diagnosis_ns)], ["Time to mitigation", fmtNs(f.time_to_mitigation_ns)], ["Actions taken", `${f.actions_taken}${f.actions_failed ? ` (${f.actions_failed} failed)` : ""}`]].map(([k, v]) => (
          <div key={k} className="card p-3"><dt className="muted text-xs">{k}</dt><dd className="num text-xl font-semibold" data-testid={`fact-${k}`}>{v}</dd></div>
        ))}
      </dl>
      <p className="muted mt-2 text-xs">Computed from recorded timestamps. "unknown" means the timestamp was never recorded; Pagerlane does not estimate it.</p>
      <label htmlFor="md" className="mt-4 mb-1 block text-sm font-semibold">Draft (Markdown). Contributing factors are left for you.</label>
      <textarea id="md" className="input mono" rows={28} value={md} onChange={(e) => { setMd(e.target.value); setMsg(undefined); }} data-testid="review-md" />
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <button className="btn btn-primary" onClick={() => void save()} disabled={!me}>Save draft</button>
        <a className="btn" href={`/api/incidents/${id}/review.md`} download data-testid="export-md">Export Markdown</a>
        <button className="btn" onClick={() => void regenerate()}>Regenerate from timeline</button>
        {r.data.saved && <span className="muted text-xs">Last saved by {r.data.review.updated_by}</span>}
        {msg && <span role="status" className="text-sm" style={{ color: "var(--good)" }}>✓ {msg}</span>}
      </div>
      {err && <div className="mt-3"><ErrorState error={err} what="the review" /></div>}
    </div>
  );
}
