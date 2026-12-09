import { useEffect, useMemo, useRef, useState } from "react";
import type { Point } from "../lib/types";
import { time } from "../lib/format";

type Props = {
  id: string;
  tickFmt?: (v: number) => string;
  title: string;
  points: Point[] | null | undefined;
  fmt: (v: number) => string;
  start: string;
  end: string;
  anomalyStart: string;
  anomalyEnd: string;
  baseline?: number | null;
  /** Label of the dashed reference line; "Baseline" unless set. */
  baselineLabel?: string;
  selected?: { start: Date; end: Date } | null;
  onSelect?: (t: Date) => void;
};

const H = 168;
const PAD = { top: 16, right: 16, bottom: 24, left: 64 };

function niceMax(v: number): number {
  if (v <= 0) return 1;
  const exp = Math.pow(10, Math.floor(Math.log10(v)));
  const f = v / exp;
  const n = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
  return n * exp;
}

// LineChart: one series per chart (never a second y-axis), the anomaly window
// as a labelled band, the baseline as a dashed reference line, a crosshair
// tooltip, and click-to-focus on the nearest point. A table view carries the
// same data for screen readers and keyboard users.
export function LineChart({ id, tickFmt, title, points, fmt, start, end, anomalyStart, anomalyEnd, baseline, baselineLabel = "Baseline", selected, onSelect }: Props) {
  const wrap = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(600);
  const [hover, setHover] = useState<number | null>(null);
  const [table, setTable] = useState(false);
  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setW(el.clientWidth));
    ro.observe(el);
    setW(el.clientWidth);
    return () => ro.disconnect();
  }, []);

  const pts = useMemo(() => (points ?? []).filter((p) => Number.isFinite(p.v)).map((p) => ({ t: new Date(p.t).getTime(), v: p.v })), [points]);
  const t0 = new Date(start).getTime();
  const t1 = new Date(end).getTime();
  const maxV = niceMax(Math.max(...pts.map((p) => p.v), baseline ?? 0, 0) * 1.1);
  const iw = Math.max(10, w - PAD.left - PAD.right);
  const ih = H - PAD.top - PAD.bottom;
  const x = (t: number) => PAD.left + ((t - t0) / Math.max(1, t1 - t0)) * iw;
  const y = (v: number) => PAD.top + ih - (v / maxV) * ih;

  const path = pts.map((p, i) => `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join("");
  const ax = Math.max(PAD.left, x(new Date(anomalyStart).getTime()));
  const bx = Math.min(PAD.left + iw, x(new Date(anomalyEnd).getTime()));
  const ticks = [0, 0.25, 0.5, 0.75, 1].map((f) => f * maxV);
  const xticks = [0, 0.25, 0.5, 0.75, 1].map((f) => t0 + f * (t1 - t0));

  const nearest = (clientX: number) => {
    const rect = wrap.current!.getBoundingClientRect();
    const px = clientX - rect.left;
    let best = -1;
    let bd = Infinity;
    pts.forEach((p, i) => {
      const d = Math.abs(x(p.t) - px);
      if (d < bd) {
        bd = d;
        best = i;
      }
    });
    return best;
  };

  const hp = hover !== null ? pts[hover] : null;

  if (!pts.length) {
    return (
      <figure className="m-0">
        <figcaption className="mb-1 text-sm font-semibold">{title}</figcaption>
        <p className="muted rounded-md border border-dashed p-6 text-center text-sm" style={{ borderColor: "var(--line)" }}>
          No data for {title.toLowerCase()} in this window.
        </p>
      </figure>
    );
  }

  return (
    <figure className="m-0" aria-labelledby={`${id}-cap`}>
      <div className="mb-1 flex items-baseline justify-between gap-2">
        <figcaption id={`${id}-cap`} className="text-sm font-semibold">{title}</figcaption>
        <button className="muted text-xs underline" onClick={() => setTable((v) => !v)} aria-pressed={table}>
          {table ? "Show chart" : "Show as table"}
        </button>
      </div>
      {table ? (
        <div className="max-h-56 overflow-auto rounded-md border" style={{ borderColor: "var(--line)" }}>
          <table className="num w-full text-sm">
            <caption className="sr-only">{title} by time</caption>
            <thead><tr className="muted text-left"><th className="px-2 py-1">Time</th><th className="px-2 py-1">{title}</th><th className="px-2 py-1">In anomaly window</th><th></th></tr></thead>
            <tbody>
              {pts.map((p) => {
                const inA = p.t >= new Date(anomalyStart).getTime() && p.t <= new Date(anomalyEnd).getTime();
                return (
                  <tr key={p.t} className="border-t" style={{ borderColor: "var(--line)" }}>
                    <td className="px-2 py-1">{time(new Date(p.t).toISOString())}</td>
                    <td className="px-2 py-1">{fmt(p.v)}</td>
                    <td className="px-2 py-1">{inA ? "yes" : ""}</td>
                    <td className="px-2 py-1">{onSelect && <button className="underline" onClick={() => onSelect(new Date(p.t))}>Traces and logs</button>}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : (
        <div
          ref={wrap}
          className="relative select-none"
          style={{ cursor: onSelect ? "crosshair" : "default" }}
          onPointerMove={(e) => setHover(nearest(e.clientX))}
          onPointerLeave={() => setHover(null)}
          onClick={(e) => {
            const i = nearest(e.clientX);
            if (i >= 0 && onSelect) onSelect(new Date(pts[i].t));
          }}
        >
          <svg width={w} height={H} role="img" aria-label={`${title}. ${pts.length} points. Click a point to see traces and logs at that time.`}>
            {ticks.map((v) => (
              <g key={v}>
                <line x1={PAD.left} x2={PAD.left + iw} y1={y(v)} y2={y(v)} stroke="var(--grid)" strokeWidth={1} />
                <text x={PAD.left - 6} y={y(v) + 4} textAnchor="end" fontSize={11} fill="var(--ink-2)" className="num">{(tickFmt ?? fmt)(v)}</text>
              </g>
            ))}
            {xticks.map((t, i) => (
              <text key={t} x={x(t)} y={H - 6} textAnchor={i === 0 ? "start" : i === xticks.length - 1 ? "end" : "middle"} fontSize={11} fill="var(--ink-2)" className="num">
                {new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
              </text>
            ))}
            {bx > ax && (
              <g>
                <rect x={ax} y={PAD.top} width={bx - ax} height={ih} fill="var(--anomaly)" />
                <line x1={ax} x2={ax} y1={PAD.top} y2={PAD.top + ih} stroke="var(--anomaly-edge)" strokeWidth={1} strokeDasharray="3 3" />
                <text x={bx - ax > 100 ? ax + 4 : bx - 4} y={PAD.top - 4} textAnchor={bx - ax > 100 ? "start" : "end"} fontSize={11} fill="var(--ink-2)">Anomaly window</text>
              </g>
            )}
            {selected && (
              <rect x={x(selected.start.getTime())} y={PAD.top} width={Math.max(2, x(selected.end.getTime()) - x(selected.start.getTime()))} height={ih} fill="none" stroke="var(--accent)" strokeWidth={2} rx={2} />
            )}
            {baseline != null && Number.isFinite(baseline) && (
              <g>
                <line x1={PAD.left} x2={PAD.left + iw} y1={y(baseline)} y2={y(baseline)} stroke="var(--ink-2)" strokeWidth={1} strokeDasharray="5 4" />
                <text x={PAD.left + 4} y={y(baseline) - 4} textAnchor="start" fontSize={11} fill="var(--ink-2)">{baselineLabel} {fmt(baseline)}</text>
              </g>
            )}
            <line x1={PAD.left} x2={PAD.left + iw} y1={PAD.top + ih} y2={PAD.top + ih} stroke="var(--axis)" />
            <path d={path} fill="none" stroke="var(--series-1)" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
            {hp && (
              <g>
                <line x1={x(hp.t)} x2={x(hp.t)} y1={PAD.top} y2={PAD.top + ih} stroke="var(--ink-2)" strokeWidth={1} />
                <circle cx={x(hp.t)} cy={y(hp.v)} r={4.5} fill="var(--series-1)" stroke="var(--surface)" strokeWidth={2} />
              </g>
            )}
          </svg>
          {hp && (
            <div className="card pointer-events-none absolute z-10 px-2 py-1 text-xs shadow" style={{ left: Math.min(w - 170, x(hp.t) + 10), top: 4 }}>
              <div className="num text-sm font-semibold">{fmt(hp.v)}</div>
              <div className="muted">{title} · {time(new Date(hp.t).toISOString())}</div>
              {onSelect && <div className="muted">Click for traces and logs</div>}
            </div>
          )}
        </div>
      )}
    </figure>
  );
}
