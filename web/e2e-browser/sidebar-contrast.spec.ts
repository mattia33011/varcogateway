// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect } from "@playwright/test";

import { chooseTheme, open, settle, sizeOf, test, themes } from "./support";

/**
 * axe cannot decide the colors of the items of the sidebar: the count of each
 * one is drawn over its link, and it answers "incomplete" for the label of the
 * active page. The WCAG formula is applied here to what the browser computed.
 */
test.describe("contrast of the navigation, measured here", () => {
  for (const theme of themes) {
    test(`${theme} theme`, async ({ page }) => {
      test.skip(sizeOf(page) !== "1280", "the sidebar is a drawer on a phone");
      await chooseTheme(page, theme);
      await open(page, "/consumers");
      await expect(
        page.getByRole("heading", { level: 1, name: "Consumers" }),
      ).toBeVisible();
      await settle(page);

      const ratios = await page.evaluate(() => {
        const channel = (value: number) => {
          const unit = value / 255;
          return unit <= 0.03928
            ? unit / 12.92
            : ((unit + 0.055) / 1.055) ** 2.4;
        };
        const parse = (color: string) => {
          const match = color.match(/[\d.]+/g)!.map(Number);
          const [red, green, blue, alpha = 1] = match as [
            number,
            number,
            number,
            number?,
          ];
          return { red, green, blue, alpha };
        };
        const luminance = (c: { red: number; green: number; blue: number }) =>
          0.2126 * channel(c.red) +
          0.7152 * channel(c.green) +
          0.0722 * channel(c.blue);
        // The first opaque background up the tree.
        const background = (element: Element | null) => {
          for (let node = element; node; node = node.parentElement) {
            const color = parse(getComputedStyle(node).backgroundColor);
            if (color.alpha === 1) return color;
          }
          return { red: 255, green: 255, blue: 255, alpha: 1 };
        };
        const ratio = (text: Element, behind: Element) => {
          const foreground = parse(getComputedStyle(text).color);
          const back = background(behind);
          const [a, b] = [luminance(foreground), luminance(back)];
          return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        };
        return [...document.querySelectorAll("nav[aria-label='Main'] li")].map(
          (item) => {
            const link = item.querySelector("a")!;
            const badge = item.querySelector("[data-sidebar='menu-badge']");
            return {
              label: link.textContent,
              active: link.getAttribute("data-active"),
              label_ratio: ratio(link.querySelector("span")!, link),
              badge_ratio: badge ? ratio(badge, link) : null,
            };
          },
        );
      });
      // APIs, Consumers, History and Requests (which an approver has).
      expect(ratios.length).toBe(4);
      for (const item of ratios) {
        expect(item.label_ratio, `${item.label} label`).toBeGreaterThanOrEqual(
          4.5,
        );
        if (item.badge_ratio !== null) {
          expect(
            item.badge_ratio,
            `${item.label} count`,
          ).toBeGreaterThanOrEqual(4.5);
        }
      }
    });
  }
});
