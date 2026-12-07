import { defineConfig, devices } from "@playwright/test";

// PAGERLANE_URL: where Pagerlane runs (default http://localhost:8088).
// E2E_TARGET: "demo" (real OpenTelemetry Demo), "realstack" (real backends,
// synthetic workload) or "fakestack" (test double, fast).
const demo = process.env.E2E_TARGET === "demo" || process.env.E2E_TARGET === "realstack";

export default defineConfig({
  testDir: "./tests",
  timeout: demo ? 15 * 60_000 : 90_000,
  expect: { timeout: demo ? 30_000 : 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["list"], ["json", { outputFile: "results/report.json" }], ["html", { open: "never", outputFolder: "results/html" }]],
  use: {
    baseURL: process.env.PAGERLANE_URL ?? "http://localhost:8088",
    trace: "off",
    screenshot: "only-on-failure",
    video: process.env.E2E_VIDEO ? "on" : "off",
    acceptDownloads: true,
    launchOptions: process.env.PW_CHROMIUM_PATH ? { executablePath: process.env.PW_CHROMIUM_PATH } : undefined,
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 960 } } }],
  outputDir: "results/artifacts",
});
