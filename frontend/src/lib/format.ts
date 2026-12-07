export function pct(v: number | null | undefined, digits = 1): string {
  if (v === null || v === undefined || Number.isNaN(v)) return "no data";
  const p = v * 100;
  if (p !== 0 && Math.abs(p) < 0.1) return "<0.1%";
  return `${p.toFixed(digits)}%`;
}

export function ms(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return "no data";
  if (v >= 1000) return `${(v / 1000).toFixed(2)} s`;
  return `${v.toFixed(v < 10 ? 1 : 0)} ms`;
}

export function rate(v: number | null | undefined): string {
  if (v === null || v === undefined || Number.isNaN(v)) return "no data";
  return `${v < 10 ? v.toFixed(2) : v.toFixed(0)} req/s`;
}

export function time(iso: string | null | undefined): string {
  if (!iso) return "—";
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

export function dateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  return new Date(iso).toLocaleString([], { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

export function duration(msTotal: number): string {
  const s = Math.max(0, Math.round(msTotal / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${r}s`;
  return `${r}s`;
}

export function since(iso: string, now = Date.now()): string {
  return duration(now - new Date(iso).getTime());
}

// ratioChange describes current vs baseline in words, e.g. "41% vs 0.2% baseline".
export function changeWord(cur: number | null, base: number | null): "up" | "down" | "flat" | "unknown" {
  if (cur === null || base === null) return "unknown";
  if (base === 0) return cur > 0 ? "up" : "flat";
  const r = cur / base;
  if (r > 1.5) return "up";
  if (r < 0.67) return "down";
  return "flat";
}
