// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { mkdirSync } from "node:fs";
import { join } from "node:path";

import AxeBuilder from "@axe-core/playwright";
import { expect, test as base, type Page } from "@playwright/test";

/** Where the screenshots go; CI uploads this directory. */
export const shotsDir = join(import.meta.dirname, "..", "screenshots");

export const themes = ["dark", "light"] as const;
export type Theme = (typeof themes)[number];

/**
 * Every page of a test is watched: the app must not log an error or a
 * warning, and must not ask for anything outside the origin it came from (no
 * font, script or image of a CDN). Checked when the test ends, so that every
 * screen and every flow is covered without repeating the assertion.
 */
export const test = base.extend<{ watched: void }>({
  watched: [
    async ({ page, baseURL }, use) => {
      const origin = new URL(baseURL!).origin;
      const problems: string[] = [];
      // The "unreachable" screen exists because requests fail: the browser
      // itself then logs "Failed to load resource". Nothing else is excused.
      const failing = () =>
        test.info().annotations.some((a) => a.type === "network-failure");
      page.on("console", (message) => {
        if (failing() && message.text().startsWith("Failed to load resource")) {
          return;
        }
        if (message.type() === "error" || message.type() === "warning") {
          problems.push(`console ${message.type()}: ${message.text()}`);
        }
      });
      page.on("pageerror", (error) => problems.push(`page error: ${error}`));
      page.on("request", (request) => {
        const url = new URL(request.url());
        // data: and blob: URLs are not requests to a host.
        if (/^https?:$/.test(url.protocol) && url.origin !== origin) {
          problems.push(`request to another origin: ${request.url()}`);
        }
      });
      await use();
      expect(problems, "console and network problems").toEqual([]);
    },
    { auto: true },
  ],
});

/** The theme is chosen the way a person does: the stored choice of the panel. */
export async function chooseTheme(page: Page, theme: Theme) {
  await page.addInitScript((value) => {
    window.localStorage.setItem("varco-theme", value);
  }, theme);
}

/** Opens a path of the panel as a scenario of the mock (`?mock=`). */
export async function open(page: Page, path: string, scenario = "editor") {
  const url = new URL(path, "http://panel.invalid");
  url.searchParams.set("mock", scenario);
  await page.goto(`${url.pathname}${url.search}`);
}

/** Waits until nothing is loading or moving, so that colors are the final ones. */
export async function settle(page: Page) {
  await expect(page.getByText(/^Loading/)).toHaveCount(0);
  await page.evaluate(() =>
    Promise.all(document.getAnimations().map((a) => a.finished)),
  );
}

const slug = (text: string) => text.replace(/[^a-z0-9]+/gi, "-").toLowerCase();

/**
 * axe in the real browser, with the contrast rule on, over the whole page
 * (dialogs included): any violation fails the test. Then the screenshot.
 */
export async function inspect(
  page: Page,
  name: string,
  theme: Theme,
  size: string,
) {
  await settle(page);
  const result = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"])
    .analyze();
  const summary = result.violations.map((violation) => ({
    rule: violation.id,
    impact: violation.impact,
    nodes: violation.nodes.map((node) => ({
      target: node.target.join(" "),
      why: node.any
        .concat(node.all, node.none)
        .map((check) => check.message)
        .join(" | "),
    })),
  }));
  const dir = join(shotsDir, `${theme}-${size}`);
  mkdirSync(dir, { recursive: true });
  await page.screenshot({
    path: join(dir, `${slug(name)}.png`),
    fullPage: true,
  });
  expect(summary, `axe violations on ${name} (${theme}, ${size})`).toEqual([]);
}

/** "desktop" (1280 px) or "mobile" (390 px), from the project of the run. */
export const sizeOf = (page: Page) =>
  page.viewportSize()!.width >= 1000 ? "1280" : "390";
