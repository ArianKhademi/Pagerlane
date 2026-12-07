import { expect, test } from "@playwright/test";

test("unknown incident shows an actionable error state", async ({ page }) => {
  await page.goto("/incidents/999999");
  await expect(page.getByRole("alert")).toContainText("Could not load this incident");
  await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Back to alerts" })).toBeVisible();
});

test("shortcut help opens with ? and closes with Escape", async ({ page }) => {
  await page.goto("/");
  const res = await page.request.get("/api/incidents");
  const list = await res.json();
  test.skip(!list.length, "needs an incident");
  await page.goto(`/incidents/${list[0].id}`);
  await page.getByTestId("incident-title").waitFor();
  await page.keyboard.press("?");
  await expect(page.getByRole("dialog", { name: "Keyboard shortcuts" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
});
