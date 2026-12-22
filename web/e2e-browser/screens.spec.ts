// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect, type Page } from "@playwright/test";

import {
  chooseTheme,
  inspect,
  open,
  settle,
  sizeOf,
  test,
  themes,
} from "./support";

interface Screen {
  name: string;
  scenario?: string;
  path: string;
  /** The heading that says the screen has loaded. */
  heading: string | RegExp;
  /** The screen is about requests that fail: the browser logs them. */
  networkFailure?: boolean;
  /** Runs before the page opens. */
  before?: (page: Page) => Promise<void>;
  /** Brings the screen to the state to look at (a dialog, a filter). */
  prepare?: (page: Page) => Promise<void>;
}

const dialog = (page: Page) => page.getByRole("dialog");

const screens: Screen[] = [
  // The list, with the banner of a policy of others.
  { name: "list", path: "/apis", heading: "APIs" },
  {
    name: "list filtered to needs attention",
    path: "/apis",
    heading: "APIs",
    prepare: async (page) => {
      await page
        .getByRole("group", { name: "Filter" })
        .getByRole("button", { name: /Needs attention/ })
        .click();
    },
  },
  {
    name: "list search without a match",
    path: "/apis",
    heading: "APIs",
    prepare: async (page) => {
      await page.getByLabel("Search APIs").fill("nothing-like-this");
    },
  },
  {
    name: "list read-only",
    scenario: "read-only",
    path: "/apis",
    heading: "APIs",
  },
  // One API in each status.
  { name: "api ready", path: "/apis/orders", heading: "orders" },
  {
    name: "api error foreign policy",
    path: "/apis/payments",
    heading: "payments",
  },
  { name: "api waiting", path: "/apis/weather", heading: "weather" },
  { name: "api deleting", path: "/apis/legacy", heading: "legacy" },
  { name: "api draft", path: "/apis/reports", heading: "reports" },
  {
    name: "api draft conflict",
    path: "/apis/orders-next",
    heading: "orders-next",
  },
  {
    name: "api configuration",
    path: "/apis/orders?tab=configuration",
    heading: "orders",
  },
  {
    name: "api configuration pending changes",
    path: "/apis/payments?tab=configuration",
    heading: "payments",
  },
  { name: "api access", path: "/apis/orders?tab=access", heading: "orders" },
  {
    name: "api advanced",
    path: "/apis/orders?tab=advanced",
    heading: "orders",
  },
  {
    name: "api read-only",
    scenario: "read-only",
    path: "/apis/orders",
    heading: "orders",
  },
  // The address change: preparing, verifying, failed.
  {
    name: "address change preparing",
    scenario: "address-change",
    path: "/apis/moving-prepare",
    heading: "moving-prepare",
  },
  {
    name: "address change verifying",
    scenario: "address-change",
    path: "/apis/moving-verify",
    heading: "moving-verify",
  },
  {
    name: "address change failed",
    scenario: "address-change",
    path: "/apis/moving-failed",
    heading: "moving-failed",
  },
  {
    name: "list with address changes",
    scenario: "address-change",
    path: "/apis",
    heading: "APIs",
  },
  // Consumers, with Keys in every state.
  { name: "consumers", path: "/consumers", heading: "Consumers" },
  {
    name: "consumers with keys in every state",
    scenario: "key-states",
    path: "/consumers",
    heading: "Consumers",
  },
  { name: "consumer", path: "/consumers/web-shop", heading: "web-shop" },
  {
    name: "consumer keys active revoking waiting",
    scenario: "key-states",
    path: "/consumers/partner-acme",
    heading: "partner-acme",
  },
  {
    name: "consumer keys active error",
    scenario: "key-states",
    path: "/consumers/mobile-app",
    heading: "mobile-app",
  },
  {
    name: "consumer without keys",
    scenario: "key-states",
    path: "/consumers/reporting-job",
    heading: "reporting-job",
  },
  // History and the screens of the session.
  { name: "history", path: "/history", heading: "History" },
  {
    name: "no access",
    scenario: "no-access",
    path: "/apis",
    heading: "No access",
  },
  {
    name: "signed out",
    scenario: "signed-out",
    path: "/signed-out",
    heading: "Signed out",
  },
  {
    // A second 401 within a minute of a login attempt: no redirect loop.
    name: "sign-in required",
    scenario: "signed-out",
    path: "/apis",
    heading: "Sign-in required",
    // The 401 that the screen is about.
    networkFailure: true,
    before: async (page) => {
      await page.addInitScript(() =>
        window.sessionStorage.setItem(
          "varco-login-attempt",
          String(Date.now()),
        ),
      );
    },
  },
  {
    name: "unreachable",
    scenario: "unreachable",
    path: "/apis",
    heading: "Varco is not available",
    networkFailure: true,
  },
  { name: "not found", path: "/nothing/here", heading: "Page not found" },
  // The main dialogs.
  {
    name: "dialog new api",
    path: "/apis",
    heading: "APIs",
    prepare: async (page) => {
      await page.getByRole("button", { name: "New API" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog new api refused name",
    path: "/apis",
    heading: "APIs",
    prepare: async (page) => {
      await page.getByRole("button", { name: "New API" }).first().click();
      await dialog(page).getByLabel("Name").fill("Bad Name");
      await dialog(page).getByRole("button", { name: "Create draft" }).click();
      await expect(dialog(page).getByRole("alert").first()).toBeVisible();
    },
  },
  {
    name: "dialog new consumer",
    path: "/consumers",
    heading: "Consumers",
    prepare: async (page) => {
      await page.getByRole("button", { name: "New Consumer" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog create key",
    path: "/consumers/web-shop",
    heading: "web-shop",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Create Key" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog new key shown once",
    path: "/consumers/web-shop",
    heading: "web-shop",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Create Key" }).first().click();
      await dialog(page).getByLabel(/Note/).fill("Laptop of Ada");
      await dialog(page)
        .getByRole("button", { name: /^Create/ })
        .last()
        .click();
      await expect(dialog(page).getByLabel("Key value")).toBeVisible();
    },
  },
  {
    name: "dialog revoke key",
    path: "/consumers/web-shop",
    heading: "web-shop",
    prepare: async (page) => {
      await page
        .getByRole("button", { name: /^Revoke key/ })
        .first()
        .click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog grant access",
    path: "/apis/orders?tab=access",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Grant access" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog add key to an api",
    path: "/apis/orders?tab=access",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Add key" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog delete api",
    path: "/apis/orders?tab=advanced",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Delete API" }).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog withdraw api",
    path: "/apis/orders?tab=advanced",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Withdraw" }).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
];

for (const theme of themes) {
  test.describe(`${theme} theme`, () => {
    for (const screen of screens) {
      test(screen.name, async ({ page }) => {
        if (screen.networkFailure) {
          test.info().annotations.push({ type: "network-failure" });
        }
        await chooseTheme(page, theme);
        await screen.before?.(page);
        await open(page, screen.path, screen.scenario);
        await expect(
          page.getByRole("heading", { level: 1, name: screen.heading }),
        ).toBeVisible();
        await settle(page);
        expect(
          await page.evaluate(() => document.documentElement.dataset.theme),
        ).toBe(theme === "dark" ? "menta" : "menta-light");
        await screen.prepare?.(page);
        await inspect(page, screen.name, theme, sizeOf(page));
      });
    }
  });
}
