import { useEffect, useState } from "react";
import { BrowserRouter, Link, NavLink, Route, Routes, useLocation } from "react-router-dom";
import { api, setUser } from "./lib/api";
import { useLoad, useUser } from "./lib/hooks";
import type { Meta } from "./lib/types";
import { AlertsPage } from "./pages/AlertsPage";
import { IncidentPage } from "./pages/IncidentPage";
import { ReviewPage } from "./pages/ReviewPage";
import { AuditPage } from "./pages/AuditPage";
import { StudyPage } from "./pages/StudyPage";
import { StudyTimerPage } from "./pages/StudyTimerPage";
import { StateBox } from "./components/ui";

function NameBox() {
  const user = useUser();
  const [v, setV] = useState(user);
  useEffect(() => setV(user), [user]);
  return (
    <form className="flex items-center gap-2" onSubmit={(e) => { e.preventDefault(); setUser(v); }}>
      <label htmlFor="who" className="muted text-sm">You are</label>
      <input id="who" className="input !w-36 !py-1" value={v} placeholder="your name" onChange={(e) => setV(e.target.value)} onBlur={() => v.trim() && setUser(v)} />
    </form>
  );
}

function Shell({ meta }: { meta?: Meta }) {
  const loc = useLocation();
  const bare = loc.pathname.startsWith("/study/timer/");
  const nav = ({ isActive }: { isActive: boolean }) => `rounded-md px-2 py-1 text-sm ${isActive ? "font-semibold" : "muted"}`;
  return (
    <>
      <a href="#content" className="sr-only focus:not-sr-only">Skip to content</a>
      {!bare && (
        <header className="border-b" style={{ borderColor: "var(--line)", background: "var(--surface)" }}>
          <div className="mx-auto flex max-w-[1400px] flex-wrap items-center gap-4 px-4 py-2">
            <Link to="/" className="flex items-center gap-2 font-semibold"><img src="/favicon.svg" alt="" width={22} height={22} /> Pagerlane</Link>
            <nav aria-label="Main" className="flex gap-1">
              <NavLink to="/" end className={nav}>Alerts</NavLink>
              <NavLink to="/audit" className={nav}>Audit log</NavLink>
              {meta?.study_enabled && <NavLink to="/study" className={nav}>Study</NavLink>}
            </nav>
            <span className="muted mono text-xs">deployment.environment={meta?.environment ?? "…"}</span>
            <div className="ml-auto"><NameBox /></div>
          </div>
        </header>
      )}
      <div id="content">
        <Routes>
          <Route path="/" element={<AlertsPage />} />
          <Route path="/incidents/:id" element={<IncidentPage meta={meta} />} />
          <Route path="/incidents/:id/review" element={<ReviewPage />} />
          <Route path="/audit" element={<AuditPage />} />
          <Route path="/study" element={<StudyPage />} />
          <Route path="/study/timer/:sid" element={<StudyTimerPage meta={meta} />} />
          <Route path="*" element={<div className="mx-auto max-w-xl p-6"><StateBox kind="empty" title="Page not found" action={<Link className="btn" to="/">Go to alerts</Link>} /></div>} />
        </Routes>
      </div>
    </>
  );
}

export function App() {
  const meta = useLoad(() => api.meta(), []);
  return (
    <BrowserRouter>
      <Shell meta={meta.data} />
    </BrowserRouter>
  );
}
