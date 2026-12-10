import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, getUser } from "./api";

export type Loadable<T> = { data?: T; error?: ApiError; loading: boolean; reload: () => void };

export function useLoad<T>(fn: () => Promise<T>, deps: unknown[]): Loadable<T> {
  const [state, setState] = useState<{ data?: T; error?: ApiError; loading: boolean }>({ loading: true });
  const [n, setN] = useState(0);
  const fnRef = useRef(fn);
  fnRef.current = fn;
  useEffect(() => {
    let alive = true;
    setState((s) => ({ ...s, loading: true }));
    fnRef.current().then(
      (data) => alive && setState({ data, loading: false }),
      (error: ApiError) => alive && setState((s) => ({ data: s.data, error, loading: false })),
    );
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, n]);
  const reload = useCallback(() => setN((x) => x + 1), []);
  return { ...state, reload };
}

export function useUser(): string {
  const [u, setU] = useState(getUser());
  useEffect(() => {
    const f = () => setU(getUser());
    window.addEventListener("pagerlane:user", f);
    return () => window.removeEventListener("pagerlane:user", f);
  }, []);
  return u;
}

export function useNow(intervalMs = 1000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(t);
  }, [intervalMs]);
  return now;
}

type Shortcut = { key: string; handler: () => void };

// useShortcuts binds single-key shortcuts that are ignored while typing.
export function useShortcuts(shortcuts: Shortcut[]) {
  const ref = useRef(shortcuts);
  ref.current = shortcuts;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const t = e.target as HTMLElement | null;
      if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
      if (document.querySelector("[role=dialog]")) return; // dialogs handle their own keys
      const s = ref.current.find((x) => x.key === e.key);
      if (s) {
        e.preventDefault();
        s.handler();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}

export type LiveEvent = { type: "timeline" | "incident" | "roles" | "presence"; incident_id: number; payload: unknown };

// useIncidentEvents subscribes to the incident's Server-Sent Events stream.
export function useIncidentEvents(id: number, viewer: string, onEvent: (e: LiveEvent) => void): "connecting" | "live" | "offline" {
  const [status, setStatus] = useState<"connecting" | "live" | "offline">("connecting");
  const cb = useRef(onEvent);
  cb.current = onEvent;
  useEffect(() => {
    const es = new EventSource(`/api/incidents/${id}/events?viewer=${encodeURIComponent(viewer)}`);
    es.onopen = () => setStatus("live");
    es.onerror = () => setStatus("offline");
    for (const t of ["timeline", "incident", "roles", "presence"]) {
      es.addEventListener(t, (m) => {
        setStatus("live");
        cb.current(JSON.parse((m as MessageEvent).data));
      });
    }
    return () => es.close();
  }, [id, viewer]);
  return status;
}
