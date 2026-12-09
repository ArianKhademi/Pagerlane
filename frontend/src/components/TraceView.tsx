import { useMemo } from "react";
import { api } from "../lib/api";
import { useLoad } from "../lib/hooks";
import { ms } from "../lib/format";
import { ErrorState, StateBox, Badge } from "./ui";

// TraceView is a compact waterfall: spans indented by depth, error spans
// marked with an icon and label, the incident's service highlighted.
export function TraceView({ traceId, service }: { traceId: string; service: string }) {
  const t = useLoad(() => api.trace(traceId), [traceId]);
  const rows = useMemo(() => {
    const spans = t.data?.spans ?? [];
    if (!spans.length) return [];
    const byId = new Map(spans.map((s) => [s.span_id, s]));
    const depth = (id: string): number => {
      let d = 0;
      let p = byId.get(id)?.parent_span_id;
      while (p && byId.has(p) && d < 50) {
        d++;
        p = byId.get(p)?.parent_span_id;
      }
      return d;
    };
    const t0 = Math.min(...spans.map((s) => new Date(s.start).getTime()));
    const t1 = Math.max(...spans.map((s) => new Date(s.start).getTime() + s.duration_ms));
    // Order depth-first so children sit under parents.
    const kids = new Map<string, typeof spans>();
    for (const s of spans) {
      const k = byId.has(s.parent_span_id) ? s.parent_span_id : "";
      kids.set(k, [...(kids.get(k) ?? []), s]);
    }
    for (const v of kids.values()) v.sort((a, b) => new Date(a.start).getTime() - new Date(b.start).getTime());
    const out: { s: (typeof spans)[number]; d: number; off: number; w: number }[] = [];
    const walk = (k: string) => {
      for (const s of kids.get(k) ?? []) {
        const st = new Date(s.start).getTime();
        out.push({ s, d: depth(s.span_id), off: (st - t0) / Math.max(1, t1 - t0), w: Math.max(0.004, s.duration_ms / Math.max(1, t1 - t0)) });
        walk(s.span_id);
      }
    };
    walk("");
    return out;
  }, [t.data]);

  if (t.error) return <ErrorState error={t.error} what="the trace" onRetry={t.reload} />;
  if (t.loading && !t.data) return <StateBox kind="loading" title="Loading trace…" />;
  if (!rows.length) return <StateBox kind="empty" title="This trace has no spans">The trace store returned it empty; it may still be ingesting. Retry in a few seconds.</StateBox>;
  return (
    <div className="max-h-[50vh] overflow-auto text-xs">
      <table className="w-full">
        <caption className="sr-only">Spans of trace {traceId}</caption>
        <thead className="muted text-left"><tr><th className="py-1">Span</th><th>service.name</th><th className="w-1/3">Timing</th><th className="text-right">Duration</th></tr></thead>
        <tbody>
          {rows.map(({ s, d, off, w }) => (
            <tr key={s.span_id} className="border-t align-top" style={{ borderColor: "var(--line)", background: s.service_name === service ? "var(--surface-2)" : undefined }}>
              <td className="py-1 pr-2" style={{ paddingLeft: d * 12 }}>
                {s.is_error && <span className="mr-1"><Badge tone="critical">error</Badge></span>}
                <span className="mono">{s.name}</span>
                {s.status_message && <div className="muted mono" style={{ paddingLeft: 4 }}>{s.status_message}</div>}
              </td>
              <td className="pr-2">{s.service_name}</td>
              <td>
                <div className="relative h-3 rounded" style={{ background: "var(--surface-2)" }}>
                  <div className="absolute top-0 h-3 rounded" style={{ left: `${off * 100}%`, width: `${w * 100}%`, background: s.is_error ? "var(--anomaly-edge)" : "var(--series-1)" }} />
                </div>
              </td>
              <td className="num text-right">{ms(s.duration_ms)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
