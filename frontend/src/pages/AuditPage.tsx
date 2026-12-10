import { api } from "../lib/api";
import { useLoad } from "../lib/hooks";
import { dateTime } from "../lib/format";
import { Badge, ErrorState, StateBox } from "../components/ui";
import { Link } from "react-router-dom";

export function AuditPage() {
  const a = useLoad(() => api.audit(), []);
  return (
    <div className="mx-auto max-w-6xl px-4 py-6">
      <h1 className="text-2xl font-semibold">Audit log</h1>
      <p className="muted mt-1 text-sm">Append-only. Each entry's hash covers the previous entry's hash, so an edited or deleted row breaks the chain.</p>
      {a.data && (
        <p className="mt-2 text-sm" data-testid="chain-status">
          {a.data.chain_ok ? <Badge tone="good">hash chain intact</Badge> : <Badge tone="critical">hash chain broken at entry #{a.data.first_bad_id}</Badge>}
        </p>
      )}
      {a.error && <ErrorState error={a.error} what="the audit log" onRetry={a.reload} />}
      {a.data && a.data.entries.length === 0 && <StateBox kind="empty" title="No actions yet">Actions run from an incident's Mitigate panel appear here.</StateBox>}
      {!!a.data?.entries.length && (
        <div className="mt-3 overflow-x-auto">
          <table className="card w-full text-sm">
            <thead className="muted text-left text-xs"><tr><th className="p-2">#</th><th>Time</th><th>Who</th><th>Action</th><th>Outcome</th><th>Effect</th><th>Incident</th><th>Hash</th></tr></thead>
            <tbody>
              {[...a.data.entries].reverse().map((e) => (
                <tr key={e.id} className="border-t align-top" style={{ borderColor: "var(--line)" }}>
                  <td className="p-2">{e.id}</td>
                  <td className="num whitespace-nowrap">{dateTime(e.at)}</td>
                  <td>{e.actor}</td>
                  <td className="mono">{e.action}</td>
                  <td><Badge tone={e.outcome === "succeeded" ? "good" : e.outcome === "failed" ? "critical" : "neutral"}>{e.outcome}</Badge>{e.error && <div className="text-xs" style={{ color: "var(--critical)" }}>{e.error}</div>}</td>
                  <td className="max-w-md">{e.effect}<div className="muted text-xs">{e.blast_radius}</div></td>
                  <td>{e.incident_id ? <Link className="underline" to={`/incidents/${e.incident_id}`}>#{e.incident_id}</Link> : "—"}</td>
                  <td className="mono muted text-xs">{e.hash.slice(0, 10)}…</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
