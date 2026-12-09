// Checks WCAG 2.1 contrast for every text/background token pair the UI uses,
// in light and dark mode, straight from src/index.css. Exits 1 on a failure.
//   node scripts/contrast.mjs        (npm run check:contrast)
import { readFileSync } from "node:fs";

const css = readFileSync(new URL("../src/index.css", import.meta.url), "utf8");
function tokens(block) {
  const out = {};
  for (const m of block.matchAll(/--([\w-]+):\s*(#[0-9a-fA-F]{6})\s*;/g)) out[m[1]] = m[2];
  return out;
}
const light = tokens(css.slice(0, css.indexOf("prefers-color-scheme: dark")));
const dark = { ...light, ...tokens(css.slice(css.indexOf("prefers-color-scheme: dark"))) };

const lum = (hex) => {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
};
const ratio = (a, b) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
};

// [text, background, minimum]: 4.5 for body text, 3 for UI parts (axis lines
// are decorative and not listed).
const pairs = [
  ["ink", "surface", 4.5], ["ink", "page", 4.5], ["ink", "surface-2", 4.5],
  ["ink-2", "surface", 4.5], ["ink-2", "page", 4.5], ["ink-2", "surface-2", 4.5],
  ["accent", "surface", 4.5], ["accent-ink", "accent", 4.5],
  ["critical", "surface", 4.5], ["critical", "critical-bg", 4.5],
  ["warning", "surface", 4.5], ["warning", "warning-bg", 4.5],
  ["good", "surface", 4.5], ["good", "good-bg", 4.5],
  ["series-1", "surface", 3], ["anomaly-edge", "surface", 3], ["focus", "surface", 3],
];

let failed = 0;
for (const [mode, t] of [["light", light], ["dark", dark]]) {
  console.log(`${mode} mode`);
  for (const [fg, bg, min] of pairs) {
    const r = ratio(t[fg], t[bg]);
    const ok = r >= min;
    if (!ok) failed++;
    console.log(`  ${ok ? "ok  " : "FAIL"} ${fg.padEnd(12)} on ${bg.padEnd(11)} ${r.toFixed(2)}:1 (min ${min})`);
  }
}
if (failed) {
  console.error(`${failed} pair(s) below the WCAG 2.1 AA minimum`);
  process.exit(1);
}
