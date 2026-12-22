// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { defineConfig } from "@playwright/test";

const port = 4173;

/**
 * Browser checks of the built panel (see e2e-browser/ and
 * docs/web-accessibility.md). `npm run test:browser` builds the panel with the
 * mocks (dist-mock/, never the embedded dist/) and serves it with `vite preview`.
 *
 * CHROMIUM_PATH is for a machine whose Playwright cache holds another Chromium
 * build than this version of Playwright wants; CI installs the right one.
 */
export default defineConfig({
  testDir: "./e2e-browser",
  outputDir: "./test-results",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: process.env.CI
    ? [["list"], ["html", { outputFolder: "playwright-report", open: "never" }]]
    : [["list"]],
  projects: [
    { name: "desktop", use: { viewport: { width: 1280, height: 800 } } },
    { name: "mobile", use: { viewport: { width: 390, height: 844 } } },
  ],
  use: {
    baseURL: `http://localhost:${port}`,
    // Transitions off: axe reads the final colors, not a blend.
    reducedMotion: "reduce",
    trace: "retain-on-failure",
    launchOptions: process.env.CHROMIUM_PATH
      ? { executablePath: process.env.CHROMIUM_PATH }
      : {},
  },
  webServer: {
    command: `npx vite preview --mode mock --outDir dist-mock --port ${port} --strictPort --host localhost`,
    url: `http://localhost:${port}/`,
    reuseExistingServer: false,
    timeout: 60_000,
  },
});
