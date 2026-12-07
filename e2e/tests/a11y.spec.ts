import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

// Automated WCAG 2.1 A/AA checks (axe-core) on every main page, in light and
// dark mode. Automated checks catch a subset of issues; docs/design.md lists
// what was checked by hand.
async function check(page: Page, path: string, ready: string) {
  await page.goto(path);
  await expect(page.locator(ready).first()).toBeVisible();
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  const summary = r.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.length} node(s): ${v.nodes[0]?.target.join(" ")}`);
  expect(summary, `axe violations on ${path}`).toEqual([]);
}

for (const scheme of ["light", "dark"] as const) {
  test(`no axe violations (${scheme})`, async ({ page, request }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.goto("/");
    await page.evaluate(() => localStorage.setItem("pagerlane.user", "a11y-check"));
    test.slow();
    // Against a real environment the alert may still be on its way.
    const waitMs = ["demo", "realstack"].includes(process.env.E2E_TARGET ?? "") ? 10 * 60_000 : 20_000;
    const deadline = Date.now() + waitMs;
    let alerts: { fingerprint: string }[] = [];
    while (!(alerts = await (await request.get("/api/alerts")).json()).length && Date.now() < deadline) {
      await page.waitForTimeout(10_000);
    }
    expect(alerts.length, "a firing alert is needed to open an incident").toBeGreaterThan(0);
    const inc = await (await request.post("/api/incidents", {
      headers: { "X-Pagerlane-User": "a11y-check" },
      data: { fingerprint: alerts[0].fingerprint },
    })).json();
    const id = inc.incident?.id ?? inc.id;

    await check(page, "/", "[data-testid=alert-list]");
    await check(page, `/incidents/${id}`, "[data-testid=incident-title]");
    await check(page, `/incidents/${id}/review`, "[data-testid=review-md]");
    await check(page, "/audit", "[data-testid=chain-status]");
    await check(page, "/study", "h1");
  });
}
