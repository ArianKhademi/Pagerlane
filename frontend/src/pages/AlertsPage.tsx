import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, ApiError } from "../lib/api";
import { useLoad, useNow, useUser } from "../lib/hooks";
import { duration, time } from "../lib/format";
import { Badge, ErrorState, StateBox, severityTone } from "../components/ui";

export function AlertsPage() {
  const alerts = useLoad(() => api.alerts(), []);
  const incidents = useLoad(() => api.incidents(), []);
  const now = useNow(5000);
  const nav = useNavigate();
  const me = useUser();
  const [err, setErr] = useState<ApiError>();
  const [busy, setBusy] = useState<string>();

  const openAlert = async (fp: string) => {
    setBusy(fp);
    setErr(undefined);
    try {
      const inc = await api.openIncident(fp);
      nav(`/incidents/${inc.id}`);
    } catch (e) {
      setErr(e as ApiError);
      alerts.reload();
    } finally {
      setBusy(undefined);
    }
  };

  return (
    <div className="mx-auto max-w-5xl px-4 py-6">
      <div className="mb-4 flex items-baseline justify-between">
        <h1 className="text-2xl font-semibold">Firing alerts</h1>
        <button className="btn" onClick={() => { alerts.reload(); incidents.reload(); }}>Refresh</button>
      </div>
      {!me && <p className="mb-3 rounded-md p-2 text-sm" style={{ background: "var(--warning-bg)", color: "var(--warning)" }}>▲ Enter your name in the top bar. The person who opens an incident becomes its incident commander.</p>}
      {err && <div className="mb-3"><ErrorState error={err} what="the incident" /></div>}
      {alerts.error && <ErrorState error={alerts.error} what="alerts" onRetry={alerts.reload} />}
      {alerts.loading && !alerts.data && <StateBox kind="loading" title="Loading alerts…" />}
      {alerts.data && alerts.data.length === 0 && (
        <StateBox kind="empty" title="No alerts are firing">
          Pagerlane shows alerts from Alertmanager. To rehearse, inject a fault with <code className="mono">scripts/scenarios/inject.sh S1</code>; the alert fires within a few minutes.
        </StateBox>
      )}
      {!!alerts.data?.length && (
        <ul className="space-y-2" data-testid="alert-list">
          {alerts.data.map((a) => (
            <li key={a.fingerprint} className="card flex flex-wrap items-center gap-3 p-3">
              <Badge tone={severityTone(a.severity)}>{a.severity || "no severity"}</Badge>
              <div className="min-w-0 flex-1">
                <div className="font-semibold">{a.alertname} <span className="mono muted text-sm font-normal">service.name={a.service_name || "?"}{a.service_from_config ? " (mapped in config: the alert has no service_name label)" : ""}</span></div>
                <div className="muted truncate text-sm">{a.summary || a.description}</div>
              </div>
              <div className="num muted text-sm">since {time(a.starts_at)} · {duration(now - new Date(a.starts_at).getTime())}</div>
              {a.silenced_by?.length ? <Badge tone="neutral">silenced</Badge> : null}
              {a.incident_id ? (
                <Link className="btn" to={`/incidents/${a.incident_id}`}>Go to incident #{a.incident_id}</Link>
              ) : (
                <button className="btn btn-primary" disabled={busy === a.fingerprint} onClick={() => void openAlert(a.fingerprint)} data-testid="open-alert">
                  {busy === a.fingerprint ? "Opening…" : "Open incident"}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}

      <h2 className="mt-8 mb-2 text-lg font-semibold">Recent incidents</h2>
      {incidents.error && <ErrorState error={incidents.error} what="incidents" onRetry={incidents.reload} />}
      {incidents.data && incidents.data.length === 0 && <StateBox kind="empty" title="No incidents yet">Open one from a firing alert above.</StateBox>}
      {!!incidents.data?.length && (
        <table className="card w-full text-sm">
          <thead className="muted text-left text-xs"><tr><th className="p-2">#</th><th>Title</th><th>Status</th><th>Phase</th><th>Opened</th></tr></thead>
          <tbody>
            {incidents.data.map((i) => (
              <tr key={i.id} className="border-t" style={{ borderColor: "var(--line)" }}>
                <td className="p-2"><Link className="underline" to={`/incidents/${i.id}`}>{i.id}</Link></td>
                <td>{i.title}</td>
                <td><Badge tone={i.status === "open" ? "critical" : i.status === "mitigated" ? "warning" : "good"}>{i.status}</Badge></td>
                <td className="capitalize">{i.phase}</td>
                <td className="num">{time(i.opened_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
