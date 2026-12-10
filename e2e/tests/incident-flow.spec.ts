import { expect, test, type Page } from "@playwright/test";
import { readFile } from "node:fs/promises";

// The main responder flow: alert -> root cause -> mitigation -> review export.
// Against the real demo, inject the fault first (scripts/scenarios/inject.sh S1);
// the test waits for the alert to fire.
const service = process.env.E2E_SERVICE ?? "payment";
const flag = process.env.E2E_FLAG ?? "paymentFailure";
const alertWaitMs = Number(process.env.E2E_ALERT_WAIT_MS ?? (["demo", "realstack"].includes(process.env.E2E_TARGET ?? "") ? 10 * 60_000 : 20_000));

async function signIn(page: Page, name: string) {
  await page.goto("/");
  await page.evaluate((n) => localStorage.setItem("pagerlane.user", n), name);
}

async function waitForAlert(page: Page) {
  const deadline = Date.now() + alertWaitMs;
  const row = page.getByTestId("alert-list").locator("li", { hasText: `service.name=${service}` }).first();
  for (;;) {
    await page.goto("/");
    if (await row.isVisible().catch(() => false)) return row;
    if (Date.now() > deadline) throw new Error(`no alert for service.name=${service} after ${alertWaitMs} ms`);
    await page.waitForTimeout(10_000);
  }
}

test("alert to root cause to mitigation to review export", async ({ page, browser }) => {
  test.slow();
  await signIn(page, "e2e-dana");
  const row = await waitForAlert(page);
  const opened = Date.now();
  const open = row.getByTestId("open-alert");
  if (await open.isVisible()) await open.click();
  else await row.getByRole("link", { name: /Go to incident/ }).click();

  // Detect: the summary is on one screen.
  await expect(page.getByTestId("incident-title")).toBeVisible();
  await expect(page.getByTestId("tile-error")).toContainText("%");
  await expect(page.getByTestId("leads")).toContainText("Anomaly window");
  // The change lead names this fault's flag or says no related change
  // happened; it never offers another service's flag.
  const lead = page.getByTestId("lead-change");
  await expect(lead).toContainText(new RegExp(`${flag}|No flag flip or deploy`));
  await expect(lead).not.toContainText(/cartFailure|productCatalogFailure|adHighCpu|kafkaQueueProblems/);
  test.info().annotations.push({ type: "incident_view_ms", description: String(Date.now() - opened) });

  // One click from a metric spike to the traces and logs in that window.
  const chart = page.locator("figure", { hasText: "Error ratio" }).locator("svg").first();
  const box = (await chart.boundingBox())!;
  await chart.click({ position: { x: box.width - 30, y: box.height / 2 } });
  await expect(page.getByRole("heading", { name: /Traces and logs,/ })).toBeVisible();
  await expect(page.locator("#focus")).not.toContainText("Could not load");

  // A second responder sees notes live (shared timeline over SSE).
  const ctx2 = await browser.newContext();
  const page2 = await ctx2.newPage();
  await signIn(page2, "e2e-lee");
  await page2.goto(page.url());
  await expect(page2.getByTestId("incident-title")).toBeVisible();
  await page.getByPlaceholder(/Add a note/).fill("Looking at payment Charge errors");
  await page.getByRole("button", { name: "Post" }).click();
  await expect(page2.getByTestId("timeline")).toContainText("Looking at payment Charge errors");

  // Handoffs need a note.
  await page.getByRole("button", { name: "Hand off" }).first().click();
  await page.getByLabel("Give the role to").fill("e2e-lee");
  await expect(page.getByRole("dialog").getByRole("button", { name: "Hand off" })).toBeDisabled();
  await page.getByLabel(/Handoff note/).fill("Payment errors since alert; flag rollback next");
  await page.getByRole("dialog").getByRole("button", { name: "Hand off" }).click();
  await expect(page2.getByTestId("timeline")).toContainText("handed Incident commander to e2e-lee");
  await ctx2.close();

  // Diagnose.
  await page.keyboard.press("r");
  await page.getByLabel(/What caused this/).fill(`${flag} feature flag enabled; ${service} requests failing`);
  await page.getByTestId("submit-root-cause").click();
  await expect(page.getByTestId("root-cause")).toContainText(flag);
  // The root cause can arrive over SSE before the POST returns and closes the
  // dialog; shortcuts are ignored while a dialog is open, so wait for it.
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // Mitigate behind a confirmation that states the exact effect.
  await page.keyboard.press("m");
  await page.getByLabel("Feature flag").selectOption(flag);
  await page.getByLabel("Set it to").selectOption("off");
  await page.getByRole("button", { name: "Review effect…" }).click();
  await expect(page.getByTestId("effect")).toContainText(`Change feature flag ${flag} from`);
  await expect(page.getByTestId("blast-radius")).toContainText("deployment.environment=");
  await page.getByTestId("confirm-action").click();
  await expect(page.getByRole("status").filter({ hasText: "Logged as audit entry" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByTestId("timeline")).toContainText(`Change feature flag ${flag}`);

  // Review: draft from the timeline, exported as Markdown.
  await page.keyboard.press("v");
  await expect(page.getByTestId("fact-Time to mitigation")).not.toHaveText("unknown");
  const [dl] = await Promise.all([page.waitForEvent("download"), page.getByTestId("export-md").click()]);
  const md = await readFile((await dl.path())!, "utf8");
  expect(md).toContain("# Post-incident review");
  expect(md).toContain("| Time to mitigation |");
  expect(md).toContain(`Change feature flag ${flag}`);
  expect(md).toContain("## Contributing factors");

  // Audit log is intact and shows both records.
  await page.goto("/audit");
  await expect(page.getByTestId("chain-status")).toContainText("hash chain intact");
  await expect(page.locator("table")).toContainText("flag_rollback");
});
