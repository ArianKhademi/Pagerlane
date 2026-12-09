// Checks the study's Grafana baseline as an anonymous visitor would use it:
// no login, no cookies. For each data source it runs one query through
// /api/ds/query (what Explore sends) and opens Explore with that query,
// saving a screenshot. It also lists the firing alerts Grafana shows from
// the external Alertmanager.
//
//   node scripts/grafana_baseline_check.mjs CHECKS.json OUTDIR
//
// CHECKS.json: {"grafana": "http://localhost:3000", "alertmanager_uid": "alertmanager",
//   "range": "now-1h", "checks": [{"uid": "prometheus", "type": "prometheus",
//   "query": {"expr": "up"}}, ...]}
// A check may carry "name" (default: its uid) when one data source is checked
// with more than one query.
// Needs Playwright (the e2e/ package's install). Prints one JSON line per check.
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(path.join(root, "e2e", "package.json"));
const { chromium } = require("@playwright/test");

const [cfgFile, outDir] = process.argv.slice(2);
if (!cfgFile || !outDir) {
  console.error("usage: node scripts/grafana_baseline_check.mjs CHECKS.json OUTDIR");
  process.exit(2);
}
const cfg = JSON.parse(readFileSync(cfgFile, "utf8"));
const base = cfg.grafana.replace(/\/$/, "");
const from = cfg.range ?? "now-1h";
mkdirSync(outDir, { recursive: true });

const results = [];
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await ctx.newPage();

const settings = await (await fetch(`${base}/api/frontend/settings`)).json();
// The anonymous visitor's role, as the Grafana page itself sees it.
await page.goto(`${base}/explore`);
const boot = await page.evaluate(() => {
  const u = window.grafanaBootData?.user ?? {};
  return { role: u.orgRole, signedIn: u.isSignedIn, login: u.login };
});
const anon = { role: boot.role ?? "?", signedIn: boot.signedIn, anonymousEnabled: settings.anonymousEnabled,
  explore: !/\/login/.test(page.url()) };
console.log(JSON.stringify({ grafana: base, version: settings.buildInfo?.version, anonymous: anon }));

for (const c of cfg.checks) {
  const q = { refId: "A", datasource: { uid: c.uid, type: c.type }, ...c.query };
  const t0 = Date.now();
  const res = await fetch(`${base}/api/ds/query`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ queries: [q], from, to: "now" }),
  });
  const body = await res.json().catch(() => ({}));
  const frames = body.results?.A?.frames ?? [];
  const rows = frames.reduce((n, f) => n + (f.data?.values?.[0]?.length ?? 0), 0);
  const name = c.name ?? c.uid;
  const r = { name, uid: c.uid, type: c.type, http: res.status, ms: Date.now() - t0, frames: frames.length, rows, error: body.results?.A?.error ?? body.message };

  const panes = { a: { datasource: c.uid, queries: [q], range: { from, to: "now" } } };
  const url = `${base}/explore?schemaVersion=1&orgId=1&panes=${encodeURIComponent(JSON.stringify(panes))}`;
  await page.goto(url);
  await page.waitForTimeout(6000);
  const shot = path.join(outDir, `explore-${name}.png`);
  await page.screenshot({ path: shot });
  const text = (await page.locator("body").innerText()).replace(/\s+/g, " ");
  r.explore_url = url;
  r.explore_login_wall = /Welcome to Grafana|Log in|Email or username/.test(text) && !/Explore/.test(text);
  // Grafana's query error box, not the word "error" in a query or legend.
  const alert = page.locator('[data-testid="data-testid Alert error"]:visible');
  r.explore_error_text = (await alert.count()) ? (await alert.first().innerText()).replace(/\s+/g, " ").slice(0, 200) : null;
  r.screenshot = path.relative(root, shot);
  results.push(r);
  console.log(JSON.stringify(r));
}

if (cfg.alertmanager_uid) {
  const res = await fetch(`${base}/api/alertmanager/${cfg.alertmanager_uid}/api/v2/alerts?active=true&silenced=false&inhibited=false`);
  const alerts = res.ok ? await res.json() : [];
  const a = { alertmanager: cfg.alertmanager_uid, http: res.status, firing: alerts.map((x) => x.labels.alertname) };
  await page.goto(`${base}/alerting/groups?alertmanager=${encodeURIComponent(cfg.alertmanager_name ?? cfg.alertmanager_uid)}`);
  await page.waitForTimeout(6000);
  const shot = path.join(outDir, "alerting-groups.png");
  await page.screenshot({ path: shot, fullPage: true });
  a.screenshot = path.relative(root, shot);
  results.push(a);
  console.log(JSON.stringify(a));
}
writeFileSync(path.join(outDir, "check.json"), JSON.stringify({ at: new Date().toISOString(), grafana: base, anonymous: anon, results }, null, 2) + "\n");
await browser.close();
