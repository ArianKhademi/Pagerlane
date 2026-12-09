import { useState } from "react";
import { api, ApiError } from "../lib/api";
import { useLoad } from "../lib/hooks";
import { dateTime } from "../lib/format";
import type { ActionKind, ActionPreview, ActionRequest, Incident, Meta } from "../lib/types";
import { Badge, Dialog, ErrorState, Field, StateBox } from "./ui";

type Tab = ActionKind;

// Actions offers mitigation actions. Nothing runs without a confirmation
// dialog that shows the exact effect and blast radius computed by the server
// from current state.
export function Actions({ incident, meta, onDone, me }: { incident: Incident; meta?: Meta; onDone: () => void; me: string }) {
  const [tab, setTab] = useState<Tab>("flag_rollback");
  const flags = useLoad(() => api.flags(incident.id), [incident.id]);
  const [flag, setFlag] = useState("");
  const [variant, setVariant] = useState("off");
  const [service, setService] = useState(incident.service_name);
  const [replicas, setReplicas] = useState(2);
  const [minutes, setMinutes] = useState(60);
  const [comment, setComment] = useState("");
  const [preview, setPreview] = useState<{ req: ActionRequest; p: ActionPreview; note?: string } | null>(null);
  const [err, setErr] = useState<ApiError>();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<string>();

  const chosenFlag = flag || flags.data?.flags.find((f) => f.suspect)?.key || "";
  const flagObj = flags.data?.flags.find((f) => f.key === chosenFlag);

  const request = (): ActionRequest => {
    switch (tab) {
      case "flag_rollback":
        return { kind: tab, incident_id: incident.id, params: { flag: chosenFlag, variant } };
      case "scale":
        return { kind: tab, incident_id: incident.id, params: { service, replicas } };
      case "silence":
        return { kind: tab, incident_id: incident.id, params: { duration_minutes: minutes, comment } };
    }
  };

  const review = async (req = request(), note?: string) => {
    setErr(undefined);
    setResult(undefined);
    setBusy(true);
    try {
      setPreview({ req, p: await api.preview(req), note });
    } catch (e) {
      setErr(e as ApiError);
    } finally {
      setBusy(false);
    }
  };

  const confirm = async () => {
    if (!preview?.p.token) return;
    setBusy(true);
    try {
      const r = await api.execute(preview.req, preview.p.token);
      setPreview(null);
      setResult(`Done: ${r.preview.effect} Logged as audit entry #${r.audit.id}.`);
      onDone();
      flags.reload();
    } catch (e) {
      const ae = e as ApiError;
      if (ae.status === 409) {
        // State moved on: show the new effect and ask again.
        await review(preview.req, `The confirmation was out of date: ${ae.message}`);
      } else {
        setPreview(null);
        setErr(ae);
        onDone();
      }
    } finally {
      setBusy(false);
    }
  };

  const tabs: { id: Tab; label: string }[] = [
    { id: "flag_rollback", label: "Roll back a feature flag" },
    { id: "scale", label: "Scale a service" },
    { id: "silence", label: "Silence the alert" },
  ];

  return (
    <div>
      <div role="tablist" aria-label="Mitigation actions" className="mb-4 flex flex-wrap gap-1">
        {tabs.map((t) => (
          <button key={t.id} role="tab" aria-selected={tab === t.id} className={`btn ${tab === t.id ? "btn-primary" : ""}`} onClick={() => { setTab(t.id); setErr(undefined); setResult(undefined); }}>
            {t.label}
          </button>
        ))}
      </div>

      {tab === "flag_rollback" && (
        <div role="tabpanel">
          {flags.error && <ErrorState error={flags.error} what="feature flags" onRetry={flags.reload} />}
          {flags.data && !flags.data.available && <StateBox kind="empty" title="Feature flags are not connected">Set flags.type and flags.url in pagerlane.yaml to enable rollback.</StateBox>}
          {flags.data?.available && (
            <>
              <Field label="Feature flag" htmlFor="act-flag" hint="Flags that changed before the anomaly, or that this service evaluates, are listed first and marked suspect.">
                <select id="act-flag" className="input" value={chosenFlag} onChange={(e) => { setFlag(e.target.value); setVariant("off"); }}>
                  <option value="">Choose a flag…</option>
                  {flags.data.flags.map((f) => (
                    <option key={f.key} value={f.key}>
                      {f.suspect ? "⚠ suspect · " : ""}{f.key} = {f.default_variant}{f.changed_at ? ` (changed ${dateTime(f.changed_at)})` : ""}
                    </option>
                  ))}
                </select>
              </Field>
              {flagObj && (
                <Field label="Set it to" htmlFor="act-variant" hint={flagObj.description}>
                  <select id="act-variant" className="input" value={variant} onChange={(e) => setVariant(e.target.value)}>
                    {flagObj.variants.map((v) => <option key={v} value={v}>{v}{v === flagObj.default_variant ? " (current)" : ""}</option>)}
                  </select>
                </Field>
              )}
              <button className="btn btn-primary" disabled={!chosenFlag || busy || !me} onClick={() => void review()}>Review effect…</button>
            </>
          )}
        </div>
      )}

      {tab === "scale" && (
        <div role="tabpanel">
          {meta && !meta.scale.available && (
            <div className="mb-3"><StateBox kind="empty" title="Scaling is unavailable here">{meta.scale.reason}</StateBox></div>
          )}
          <Field label="service.name" htmlFor="act-svc"><input id="act-svc" className="input" value={service} onChange={(e) => setService(e.target.value)} /></Field>
          <Field label="Replicas" htmlFor="act-rep"><input id="act-rep" type="number" min={0} max={50} className="input" value={replicas} onChange={(e) => setReplicas(Number(e.target.value))} /></Field>
          <button className="btn btn-primary" disabled={busy || !me || (meta ? !meta.scale.available : false)} onClick={() => void review()}>Review effect…</button>
        </div>
      )}

      {tab === "silence" && (
        <div role="tabpanel">
          <p className="muted mb-3 text-sm">Silencing stops notifications for this alert. It does not fix anything and does not count as mitigation.</p>
          <Field label="Duration" htmlFor="act-min">
            <select id="act-min" className="input" value={minutes} onChange={(e) => setMinutes(Number(e.target.value))}>
              {[15, 30, 60, 120, 240].map((m) => <option key={m} value={m}>{m} minutes</option>)}
            </select>
          </Field>
          <Field label="Comment" htmlFor="act-comment" hint={`Defaults to "Silenced from Pagerlane incident #${incident.id}".`}>
            <input id="act-comment" className="input" value={comment} onChange={(e) => setComment(e.target.value)} />
          </Field>
          <button className="btn btn-primary" disabled={busy || !me} onClick={() => void review()}>Review effect…</button>
        </div>
      )}

      {!me && <p className="mt-3 text-sm" style={{ color: "var(--warning)" }}>▲ Enter your name in the top bar first: every action records who ran it.</p>}
      {err && <div className="mt-3"><StateBox kind="error" title="The action did not run">{err.message}{err.hint ? ` ${err.hint}` : ""}</StateBox></div>}
      {result && <p role="status" className="mt-3 text-sm" style={{ color: "var(--good)" }}>✓ {result}</p>}

      {preview && (
        <Dialog title={`Confirm: ${preview.p.title}`} onClose={() => setPreview(null)} labelledBy="confirm-title"
          footer={<>
            <button className="btn" onClick={() => setPreview(null)}>Cancel</button>
            {preview.p.available && <button className="btn btn-danger" onClick={() => void confirm()} disabled={busy} data-testid="confirm-action">{busy ? "Running…" : preview.p.title}</button>}
          </>}>
          {preview.note && <p role="alert" className="mb-3 text-sm" style={{ color: "var(--warning)" }}>▲ {preview.note}</p>}
          {!preview.p.available ? (
            <StateBox kind="empty" title="This action cannot run here">{preview.p.unavailable_reason}</StateBox>
          ) : (
            <dl className="space-y-3 text-sm">
              <div><dt className="font-semibold">Exact effect</dt><dd data-testid="effect">{preview.p.effect}</dd></div>
              <div><dt className="font-semibold">Blast radius</dt><dd data-testid="blast-radius">{preview.p.blast_radius}</dd></div>
              {!!preview.p.affected?.length && <div><dt className="font-semibold">Affected service.name</dt><dd>{preview.p.affected.join(", ")}</dd></div>}
              <div><dt className="font-semibold">How to undo</dt><dd>{preview.p.undo}</dd></div>
              <div>
                {preview.p.mitigates ? <Badge tone="info">Counts as mitigation</Badge> : <Badge tone="warning">Does not mitigate</Badge>}
                <span className="muted ml-2 text-xs">Recorded in the audit log and the timeline as {me || "you"}. Confirmation expires at {dateTime(preview.p.expires_at)}.</span>
              </div>
            </dl>
          )}
        </Dialog>
      )}
    </div>
  );
}
