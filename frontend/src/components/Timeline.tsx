import { useState } from "react";
import { api, ApiError } from "../lib/api";
import { time } from "../lib/format";
import { KIND_LABELS } from "../lib/terms";
import type { TimelineEvent } from "../lib/types";
import { Badge } from "./ui";

const kindTone: Record<string, "critical" | "warning" | "good" | "neutral" | "info"> = {
  alert: "critical", action: "warning", root_cause: "good", phase: "info", role: "neutral", note: "neutral", follow_up: "info", change: "warning",
};

// Timeline is the shared, live incident timeline. New events arrive over SSE.
export function Timeline({ incidentId, events, noteRef }: { incidentId: number; events: TimelineEvent[]; noteRef: React.RefObject<HTMLTextAreaElement | null> }) {
  const [text, setText] = useState("");
  const [followUp, setFollowUp] = useState(false);
  const [err, setErr] = useState<string>();
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    setErr(undefined);
    try {
      await api.note(incidentId, text, followUp);
      setText("");
      setFollowUp(false);
    } catch (e) {
      setErr((e as ApiError).message + ((e as ApiError).hint ? ` ${(e as ApiError).hint}` : ""));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-labelledby="timeline-h" className="card flex min-h-0 flex-col">
      <h2 id="timeline-h" className="border-b px-4 py-3 font-semibold" style={{ borderColor: "var(--line)" }}>
        Timeline <span className="muted text-sm font-normal">· shared live with everyone on this incident</span>
      </h2>
      <ol className="min-h-0 flex-1 overflow-y-auto px-4 py-2" aria-live="polite" aria-relevant="additions" data-testid="timeline">
        {events.length === 0 && <li className="muted py-2 text-sm">Nothing yet. Notes, actions and role changes appear here for everyone.</li>}
        {[...events].reverse().map((ev) => (
          <li key={ev.id} className="border-b py-2 text-sm last:border-0" style={{ borderColor: "var(--line)" }}>
            <div className="flex items-center gap-2">
              <span className="num muted text-xs">{time(ev.at)}</span>
              <Badge tone={kindTone[ev.kind] ?? "neutral"}>{KIND_LABELS[ev.kind] ?? ev.kind}</Badge>
              <span className="muted truncate text-xs">{ev.actor}</span>
            </div>
            <p className="mt-1">{ev.summary}</p>
            {typeof ev.data?.handoff_note === "string" && <p className="mt-1 rounded p-2 text-xs" style={{ background: "var(--surface-2)" }}>Handoff note: {ev.data.handoff_note}</p>}
            {ev.kind === "action" && typeof ev.data?.undo === "string" && <p className="muted mt-1 text-xs">Undo: {ev.data.undo}</p>}
          </li>
        ))}
      </ol>
      <form className="border-t p-3" style={{ borderColor: "var(--line)" }} onSubmit={(e) => { e.preventDefault(); void submit(); }}>
        <label htmlFor="note" className="sr-only">Add a note</label>
        <textarea id="note" ref={noteRef} className="input" rows={2} placeholder="Add a note for everyone (n)" value={text} onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) void submit(); }} />
        <div className="mt-2 flex items-center justify-between gap-2 text-sm">
          <label className="flex items-center gap-1"><input type="checkbox" checked={followUp} onChange={(e) => setFollowUp(e.target.checked)} /> Follow-up for the review</label>
          <button className="btn" disabled={busy || !text.trim()} type="submit">Post</button>
        </div>
        {err && <p role="alert" className="mt-2 text-sm" style={{ color: "var(--critical)" }}>{err}</p>}
      </form>
    </section>
  );
}
