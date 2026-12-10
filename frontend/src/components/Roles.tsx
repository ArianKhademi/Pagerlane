import { useState } from "react";
import { api, ApiError } from "../lib/api";
import { ROLE_LABELS } from "../lib/terms";
import type { RoleAssignment } from "../lib/types";
import { Dialog, Field } from "./ui";

// Roles shows who holds each incident role. Taking a held role is a handoff
// and needs a handoff note.
export function Roles({ incidentId, roles, me, viewers }: { incidentId: number; roles: RoleAssignment[]; me: string; viewers: string[] }) {
  const [dialog, setDialog] = useState<{ role: string; holder?: string } | null>(null);
  const [to, setTo] = useState("");
  const [note, setNote] = useState("");
  const [err, setErr] = useState<string>();
  const byRole = new Map(roles.map((r) => [r.role, r]));
  const open = (role: string) => {
    setDialog({ role, holder: byRole.get(role)?.holder });
    setTo(byRole.get(role)?.holder === me ? "" : me);
    setNote("");
    setErr(undefined);
  };
  const save = async () => {
    if (!dialog) return;
    try {
      if (dialog.holder) await api.handoff(incidentId, dialog.role, to, note);
      else await api.assignRole(incidentId, dialog.role, to);
      setDialog(null);
    } catch (e) {
      setErr((e as ApiError).message);
    }
  };
  return (
    <section aria-labelledby="roles-h" className="card p-4">
      <h2 id="roles-h" className="mb-2 font-semibold">Roles</h2>
      <ul className="space-y-1 text-sm">
        {Object.keys(ROLE_LABELS).map((role) => {
          const r = byRole.get(role);
          return (
            <li key={role} className="flex items-center justify-between gap-2">
              <span><span className="muted">{ROLE_LABELS[role]}:</span> <strong>{r?.holder ?? "unassigned"}</strong></span>
              <button className="btn !px-2 !py-0.5 text-xs" onClick={() => open(role)} disabled={!me}>
                {r ? "Hand off" : "Assign"}
              </button>
            </li>
          );
        })}
      </ul>
      <p className="muted mt-3 text-xs">Viewing now: {viewers.length ? viewers.join(", ") : "just you"}</p>
      {dialog && (
        <Dialog title={dialog.holder ? `Hand off ${ROLE_LABELS[dialog.role]}` : `Assign ${ROLE_LABELS[dialog.role]}`} onClose={() => setDialog(null)}
          footer={<><button className="btn" onClick={() => setDialog(null)}>Cancel</button><button className="btn btn-primary" onClick={() => void save()} disabled={!to.trim() || (!!dialog.holder && note.trim().length < 10)}>{dialog.holder ? "Hand off" : "Assign"}</button></>}>
          {dialog.holder && <p className="muted mb-3 text-sm">Currently held by <strong>{dialog.holder}</strong>.</p>}
          <Field label="Give the role to" htmlFor="role-to"><input id="role-to" className="input" value={to} onChange={(e) => setTo(e.target.value)} /></Field>
          {dialog.holder && (
            <Field label="Handoff note (required)" htmlFor="role-note" hint="What is known, what was tried, what is next. At least 10 characters.">
              <textarea id="role-note" className="input" rows={4} value={note} onChange={(e) => setNote(e.target.value)} />
            </Field>
          )}
          {err && <p role="alert" className="text-sm" style={{ color: "var(--critical)" }}>{err}</p>}
        </Dialog>
      )}
    </section>
  );
}
