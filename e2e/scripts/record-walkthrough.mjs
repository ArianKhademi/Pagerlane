// Records the README walkthrough: one incident from alert to review export,
// paced for a human viewer. Run against a live environment with a firing
// alert (realstack or the demo), then convert to GIF:
//
//   node scripts/record-walkthrough.mjs            # writes results/walkthrough/*.webm
//   ../scripts/make-gif.sh results/walkthrough/*.webm ../docs/img/walkthrough.gif
//
// PAGERLANE_URL (default http://localhost:8088), SERVICE (payment), FLAG (paymentFailure).
import { chromium } from "@playwright/test";

const base = process.env.PAGERLANE_URL ?? "http://localhost:8088";
const service = process.env.SERVICE ?? "payment";
const flag = process.env.FLAG ?? "paymentFailure";
const pause = (ms) => new Promise((r) => setTimeout(r, ms));

const browser = await chromium.launch();

// Wait for the alert outside the recording, so the video starts with it.
for (let i = 0; ; i++) {
  const alerts = await (await fetch(`${base}/api/alerts`)).json();
  if (alerts.some((a) => a.service_name === service)) break;
  if (i > 60) throw new Error("no alert to record");
  await pause(10_000);
}

const ctx = await browser.newContext({
  viewport: { width: 1280, height: 800 },
  recordVideo: { dir: "results/walkthrough", size: { width: 1280, height: 800 } },
});
const page = await ctx.newPage();
await page.goto(base);
await page.evaluate(() => localStorage.setItem("pagerlane.user", "dana"));
await page.goto(base);

// Detect: the alert list.
const row = page.getByTestId("alert-list").locator("li", { hasText: `service.name=${service}` }).first();
await row.waitFor();
await pause(2500);
await row.getByTestId("open-alert").click();
await page.getByTestId("incident-title").waitFor();
await pause(5000);

// Diagnose: system state, then one click from the spike to traces and logs.
await page.keyboard.press("s");
await pause(1500);
const chart = page.locator("figure", { hasText: "Error ratio" }).locator("svg").first();
await chart.scrollIntoViewIfNeeded();
await pause(1500);
const box = await chart.boundingBox();
await chart.hover({ position: { x: box.width - 40, y: box.height / 2 } });
await pause(1500);
await chart.click({ position: { x: box.width - 40, y: box.height / 2 } });
await page.getByRole("heading", { name: /Traces and logs,/ }).waitFor();
await page.locator("#focus").scrollIntoViewIfNeeded();
await pause(4000);
await page.keyboard.press("c");
await page.locator("#changes").scrollIntoViewIfNeeded().catch(() => {});
await pause(3000);

// Root cause.
await page.keyboard.press("r");
await page.getByLabel(/What caused this/).pressSequentially(`${flag} feature flag set to 50%; payment Charge failing`, { delay: 25 });
await pause(800);
await page.getByTestId("submit-root-cause").click();
await pause(2500);

// Mitigate: the confirmation states the exact effect and blast radius.
await page.keyboard.press("m");
await page.getByLabel("Feature flag").selectOption(flag);
await page.getByLabel("Set it to").selectOption("off");
await pause(1200);
await page.getByRole("button", { name: "Review effect…" }).click();
await page.getByTestId("effect").waitFor();
await pause(5000);
await page.getByTestId("confirm-action").click();
await page.getByRole("status").filter({ hasText: "Done:" }).waitFor();
await pause(3000);
await page.keyboard.press("Escape");
await pause(1500);

// Review draft.
await page.keyboard.press("v");
await page.getByTestId("review-md").waitFor();
await pause(5000);
await page.mouse.wheel(0, 600);
await pause(3000);

await ctx.close();
await browser.close();
console.log("video written to results/walkthrough/");
