import { useEffect, useRef, type ReactNode } from "react";
import type { ApiError } from "../lib/api";

type Tone = "critical" | "warning" | "good" | "neutral" | "info";

const toneStyle: Record<Tone, { color: string; background: string }> = {
  critical: { color: "var(--critical)", background: "var(--critical-bg)" },
  warning: { color: "var(--warning)", background: "var(--warning-bg)" },
  good: { color: "var(--good)", background: "var(--good-bg)" },
  neutral: { color: "var(--ink-2)", background: "var(--surface-2)" },
  info: { color: "var(--accent)", background: "var(--surface-2)" },
};

const toneIcon: Record<Tone, string> = { critical: "●", warning: "▲", good: "✓", neutral: "○", info: "i" };

// Badge pairs a status colour with an icon and a text label so colour never
// carries meaning on its own.
export function Badge({ tone, children, title }: { tone: Tone; children: ReactNode; title?: string }) {
  return (
    <span title={title} className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-semibold" style={toneStyle[tone]}>
      <span aria-hidden>{toneIcon[tone]}</span>
      {children}
    </span>
  );
}

export function severityTone(sev: string): Tone {
  if (sev === "critical" || sev === "page") return "critical";
  if (sev === "warning") return "warning";
  return "neutral";
}

// StateBox is the shared empty / error / loading state. Every use says what
// happened and what to do next.
export function StateBox({ kind, title, children, action }: { kind: "empty" | "error" | "loading"; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div role={kind === "error" ? "alert" : "status"} className="rounded-lg border border-dashed p-4 text-sm" style={{ borderColor: kind === "error" ? "var(--critical)" : "var(--line)" }}>
      <p className="font-semibold" style={{ color: kind === "error" ? "var(--critical)" : "var(--ink)" }}>
        {kind === "error" ? "⚠ " : ""}
        {title}
      </p>
      {children && <div className="muted mt-1">{children}</div>}
      {action && <div className="mt-3">{action}</div>}
    </div>
  );
}

export function ErrorState({ error, what, onRetry }: { error: ApiError; what: string; onRetry?: () => void }) {
  return (
    <StateBox kind="error" title={`Could not load ${what}`} action={onRetry && <button className="btn" onClick={onRetry}>Retry</button>}>
      <p>{error.message}</p>
      {error.hint && <p className="mt-1">{error.hint}</p>}
    </StateBox>
  );
}

export function Dialog({ title, onClose, children, footer, labelledBy = "dialog-title", wide }: { title: string; onClose: () => void; children: ReactNode; footer?: ReactNode; labelledBy?: string; wide?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const prev = document.activeElement as HTMLElement | null;
    const el = ref.current;
    const first = el?.querySelector<HTMLElement>("textarea, input, select, button:not([data-close])");
    first?.focus();
    const onKey = (e: KeyboardEvent) => {
      // Only the topmost dialog reacts, so Escape closes one layer at a time.
      const dialogs = document.querySelectorAll("[role=dialog]");
      if (dialogs[dialogs.length - 1] !== el) return;
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
      if (e.key === "Tab" && el) {
        const f = Array.from(el.querySelectorAll<HTMLElement>("button, [href], input, select, textarea, [tabindex]:not([tabindex='-1'])")).filter((x) => !x.hasAttribute("disabled"));
        if (!f.length) return;
        const [a, b] = [f[0], f[f.length - 1]];
        if (e.shiftKey && document.activeElement === a) {
          e.preventDefault();
          b.focus();
        } else if (!e.shiftKey && document.activeElement === b) {
          e.preventDefault();
          a.focus();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      prev?.focus();
    };
  }, [onClose]);
  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto p-4 pt-[8vh]" style={{ background: "rgba(0,0,0,.45)" }} onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div ref={ref} role="dialog" aria-modal="true" aria-labelledby={labelledBy} className={`card w-full ${wide ? "max-w-3xl" : "max-w-lg"} p-5 shadow-xl`}>
        <div className="mb-3 flex items-start justify-between gap-4">
          <h2 id={labelledBy} className="text-lg font-semibold">{title}</h2>
          <button data-close className="btn" onClick={onClose} aria-label="Close">Esc</button>
        </div>
        {children}
        {footer && <div className="mt-5 flex justify-end gap-2">{footer}</div>}
      </div>
    </div>
  );
}

// Disclosure: summary first, details on demand. The open state is the
// caller's so keyboard shortcuts can open a section.
export function Disclosure({ id, title, summary, open, onToggle, children, shortcut, status }: { id: string; title: string; summary: ReactNode; open: boolean; onToggle: () => void; children: ReactNode; shortcut?: string; status?: ReactNode }) {
  return (
    <section id={id} className="card" aria-labelledby={`${id}-h`}>
      <h2 id={`${id}-h`} className="m-0">
        <button className="flex w-full items-center gap-3 px-4 py-3 text-left" aria-expanded={open} aria-controls={`${id}-body`} onClick={onToggle}>
          <span aria-hidden className="muted w-3">{open ? "▾" : "▸"}</span>
          <span className="font-semibold">{title}</span>
          {status}
          <span className="muted min-w-0 flex-1 truncate text-sm">{summary}</span>
          {shortcut && <kbd aria-label={`Shortcut ${shortcut}`}>{shortcut}</kbd>}
        </button>
      </h2>
      {open && (
        <div id={`${id}-body`} className="border-t px-4 py-4" style={{ borderColor: "var(--line)" }}>
          {children}
        </div>
      )}
    </section>
  );
}

export function Field({ label, children, hint, htmlFor }: { label: string; children: ReactNode; hint?: string; htmlFor: string }) {
  return (
    <div className="mb-3">
      <label htmlFor={htmlFor} className="mb-1 block text-sm font-medium">{label}</label>
      {children}
      {hint && <p className="muted mt-1 text-xs">{hint}</p>}
    </div>
  );
}
