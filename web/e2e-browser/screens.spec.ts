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

/** The lines that the address of the Backend takes, as they are read. */
const backendLines = (page: Page) =>
  page
    .locator(".stage-end code")
    .last()
    .evaluate((code) => {
      const lines = new Map<number, string>();
      const walker = document.createTreeWalker(code, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const text = node.textContent ?? "";
        for (let i = 0; i < text.length; i++) {
          const range = document.createRange();
          range.setStart(node, i);
          range.setEnd(node, i + 1);
          const top = Math.round(range.getBoundingClientRect().top);
          lines.set(top, (lines.get(top) ?? "") + text[i]);
        }
      }
      return [...lines.values()];
    });

const dialog = (page: Page) => page.getByRole("dialog");

const screens: Screen[] = [
  // The list, and next to it what needs a person.
  { name: "list", path: "/apis", heading: "APIs" },
  {
    name: "list search without a match",
    path: "/apis",
    heading: "APIs",
    prepare: async (page) => {
      await page
        .getByRole("searchbox", { name: "Find an API" })
        .fill("nothing-like-this");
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
  // Environments: the list, an API that is ahead, the promotion, a Key.
  {
    name: "environments list",
    scenario: "environments",
    path: "/apis",
    heading: "APIs",
  },
  {
    name: "environments source",
    scenario: "environments",
    path: "/apis/orders",
    heading: "orders",
  },
  {
    name: "environments target",
    scenario: "environments",
    path: "/apis/orders-production",
    heading: "orders-production",
  },
  {
    name: "environments promote again",
    scenario: "environments",
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Promote to production" }).click();
      await expect(dialog(page).getByRole("table")).toBeVisible();
    },
  },
  {
    name: "environments promote to a new api",
    scenario: "environments",
    path: "/apis/catalog",
    heading: "catalog",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Promote to production" }).click();
      await expect(dialog(page).getByLabel("Name")).toBeVisible();
    },
  },
  {
    name: "environments new key",
    scenario: "environments",
    path: "/consumers/web-shop",
    heading: "web-shop",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Create Key" }).click();
      await expect(dialog(page).getByLabel("Environment")).toBeVisible();
    },
  },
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
    name: "api edit",
    path: "/apis/orders?tab=configuration",
    heading: "orders",
  },
  {
    name: "api edit pending changes",
    path: "/apis/payments?tab=configuration",
    heading: "payments",
  },
  {
    name: "api edit prefix to replace",
    path: "/apis/orders?tab=configuration",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("radio", { name: "Replace the prefix" }).click();
      await page.getByLabel("New prefix").focus();
      await page.getByLabel("New prefix").blur();
      await page.getByRole("button", { name: "Save draft" }).click();
      await expect(
        page.getByText("Enter the path that replaces the prefix."),
      ).toBeVisible();
    },
  },
  {
    name: "api keys of a consumer",
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Manage web-shop" }).click();
      await expect(
        page.getByRole("list", { name: "Keys of web-shop" }),
      ).toBeVisible();
    },
  },
  { name: "api public", path: "/apis/catalog", heading: "catalog" },
  {
    name: "api yaml",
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
  // What is close to breaking, before it breaks.
  {
    name: "list with warnings",
    scenario: "warnings",
    path: "/apis",
    heading: "APIs",
  },
  {
    name: "api with warnings",
    scenario: "warnings",
    path: "/apis/orders",
    heading: "orders",
  },
  {
    name: "consumer with keys that end",
    scenario: "warnings",
    path: "/consumers/partner-acme",
    heading: "partner-acme",
  },
  {
    name: "replace key dialog",
    scenario: "warnings",
    path: "/consumers/partner-acme",
    heading: "partner-acme",
    prepare: async (page) => {
      await page.getByRole("button", { name: /^Replace key vk_Ab12/ }).click();
      await dialog(page)
        .getByLabel("Expiry of the new Key")
        .selectOption("date");
    },
  },
  {
    name: "expiry dialog",
    scenario: "warnings",
    path: "/consumers/partner-acme",
    heading: "partner-acme",
    prepare: async (page) => {
      await page
        .getByRole("button", { name: /^Expire sooner/ })
        .first()
        .click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "duplicate dialog",
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Duplicate" }).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "test request with its answer",
    path: "/apis/orders?tab=test",
    heading: "orders",
    prepare: async (page) => {
      await page.getByLabel("Method").selectOption("POST");
      await page.getByRole("button", { name: "Add header" }).click();
      await page.getByRole("button", { name: "Send", exact: true }).click();
      await expect(page.getByText("The Gateway refused this.")).toBeVisible();
    },
  },
  {
    name: "traffic",
    path: "/apis/orders?tab=traffic",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("slider", { name: "Requests in time" }).focus();
      await page.getByText("Show as a table").click();
      await page.getByRole("slider", { name: "Requests in time" }).focus();
    },
  },
  {
    name: "recorded calls",
    path: "/apis/orders?tab=traffic",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Record calls" }).click();
      await page.getByRole("button", { name: /201.*POST/ }).click();
      await expect(page.getByLabel("Request, headers")).toBeVisible();
    },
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
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Grant access" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog add key to an api",
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Add key" }).first().click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog delete api",
    path: "/apis/orders",
    heading: "orders",
    prepare: async (page) => {
      await page.getByRole("button", { name: "Delete API" }).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog withdraw api",
    path: "/apis/orders",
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

test("the address of the Backend is never cut inside the port", async ({
  page,
}, { project }) => {
  test.skip(project.name === "mobile", "The widths are set here.");
  await open(page, "/apis/orders");
  for (const width of [900, 1100, 1150, 1200, 1250, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    const lines = await backendLines(page);
    expect(lines.join(""), `${width}`).toBe("shop/orders:8080");
    expect(lines.at(-1), `${width}`).toMatch(/:8080$/);
  }
});
