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

/**
 * The screens of the access requests, as the Developer (Dana, scenario
 * `developer`) and the approver (Omar, scenario `approver`) see them: the
 * catalog, My applications, Requests and the owner and Key limit of the
 * Consumers. Same checks as screens.spec.ts, plus the layout ones below.
 */
interface Screen {
  name: string;
  scenario: "developer" | "approver";
  path: string;
  heading: string | RegExp;
  /** The screen is about a refusal: the browser logs the failed request. */
  networkFailure?: boolean;
  /** Brings the screen to the state to look at (a dialog, a request). */
  prepare?: (page: Page) => Promise<void>;
}

const dialog = (page: Page) => page.getByRole("dialog");

const request = (page: Page, label: string | RegExp) =>
  page.getByRole("button", { name: label }).first();

/** The form that asks for access, on the page of an API of the catalog. */
const form = (page: Page) =>
  page.getByRole("form", { name: /^Ask for access/ });

const ask = async (page: Page, application: string) => {
  await form(page).getByLabel("Application name").fill(application);
  await form(page).getByRole("button", { name: "Send request" }).click();
};

/** Opens a request from the list: on a phone it is a page of its own. */
const openRequest = async (page: Page, application: string, api: string) => {
  await page
    .getByRole("link", { name: new RegExp(`^${application} .* for ${api} `) })
    .click();
  await expect(
    page.getByRole("heading", {
      level: 1,
      name: new RegExp(`${application}.* call ${api}`),
    }),
  ).toBeVisible();
};

const screens: Screen[] = [
  // The Developer's catalog.
  { name: "catalog", scenario: "developer", path: "/apis", heading: "APIs" },
  {
    name: "catalog search without a match",
    scenario: "developer",
    path: "/apis?q=nothing-like-this",
    heading: "APIs",
  },
  {
    name: "catalog api granted",
    scenario: "developer",
    path: "/apis/inventory",
    heading: "inventory",
  },
  {
    name: "catalog api pending and granted",
    scenario: "developer",
    path: "/apis/orders",
    heading: "orders",
  },
  {
    name: "catalog api rejected",
    scenario: "developer",
    path: "/apis/shipping",
    heading: "shipping",
  },
  {
    name: "catalog api public",
    scenario: "developer",
    path: "/apis/catalog",
    heading: "catalog",
  },
  {
    name: "catalog api to ask for",
    scenario: "developer",
    path: "/apis/notifications",
    heading: "notifications",
  },
  {
    name: "request access refused name",
    scenario: "developer",
    path: "/apis/notifications",
    heading: "notifications",
    prepare: async (page) => {
      await form(page).getByLabel("Application name").fill("Bad Name");
      await expect(form(page).getByRole("alert").first()).toBeVisible();
    },
  },
  {
    name: "request access name in use",
    networkFailure: true,
    scenario: "developer",
    path: "/apis/notifications",
    heading: "notifications",
    prepare: async (page) => {
      // The name of an application of another person.
      await ask(page, "billing-portal");
      await expect(form(page).getByRole("alert").first()).toBeVisible();
    },
  },
  {
    name: "request access sent",
    scenario: "developer",
    path: "/apis/notifications",
    heading: "notifications",
    prepare: async (page) => {
      await ask(page, "stock-report");
      await expect(page.getByText("Request sent")).toBeVisible();
    },
  },
  // My applications.
  {
    name: "applications",
    scenario: "developer",
    path: "/applications",
    heading: "My applications",
  },
  {
    name: "application with keys in every state",
    scenario: "developer",
    path: "/applications/checkout-web",
    heading: "checkout-web",
  },
  {
    name: "application key limit reached",
    scenario: "developer",
    path: "/applications/mobile-app",
    heading: "mobile-app",
    prepare: async (page) => {
      await expect(page.getByText(/^Limit reached/)).toBeVisible();
    },
  },
  {
    name: "application approved without a key",
    scenario: "developer",
    path: "/applications/partner-sync",
    heading: "partner-sync",
  },
  {
    name: "dialog create key from my applications",
    scenario: "developer",
    path: "/applications/checkout-web",
    heading: "checkout-web",
    prepare: async (page) => {
      await request(page, "Create Key for checkout-web").click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog new key shown once from my applications",
    scenario: "developer",
    path: "/applications/partner-sync",
    heading: "partner-sync",
    prepare: async (page) => {
      await request(page, "Create your first Key for partner-sync").click();
      await dialog(page).getByLabel(/Note/).fill("Laptop of Dana");
      await dialog(page).getByRole("button", { name: "Create key" }).click();
      await expect(dialog(page).getByLabel("Key value")).toBeVisible();
    },
  },
  {
    name: "dialog revoke key from my applications",
    scenario: "developer",
    path: "/applications/checkout-web",
    heading: "checkout-web",
    prepare: async (page) => {
      await request(page, /^Revoke key vk_8f3aQ of checkout-web$/).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog withdraw request",
    scenario: "developer",
    path: "/applications/checkout-web",
    heading: "checkout-web",
    prepare: async (page) => {
      await request(page, /^Withdraw request of checkout-web/).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  // The approver's Requests.
  {
    name: "requests",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
  },
  {
    name: "requests with the answered",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
    prepare: async (page) => {
      await request(page, /^Show \d+ answered$/).click();
      await expect(page.getByRole("list", { name: "Answered" })).toBeVisible();
    },
  },
  {
    name: "request to decide",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
    prepare: (page) => openRequest(page, "ops-dashboard", "orders"),
  },
  {
    name: "request asked before",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
    prepare: (page) => openRequest(page, "label-printer", "shipping"),
  },
  {
    name: "request rejected",
    scenario: "approver",
    path: "/requests?q=partner-sync",
    heading: "Requests",
    prepare: (page) => openRequest(page, "partner-sync", "shipping"),
  },
  {
    name: "requests search without a match",
    scenario: "approver",
    path: "/requests?q=nothing-like-this",
    heading: "Requests",
  },
  {
    name: "dialog approve request",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
    prepare: async (page) => {
      await openRequest(page, "checkout-web", "orders");
      await request(page, /^Approve checkout-web on orders$/).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog reject request",
    scenario: "approver",
    path: "/requests",
    heading: "Requests",
    prepare: async (page) => {
      await openRequest(page, "ops-dashboard", "orders");
      await request(page, /^Reject ops-dashboard on orders$/).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  // What an Operator sees of owners and the Key limit.
  {
    name: "consumers with owners",
    scenario: "approver",
    path: "/consumers",
    heading: "Consumers",
  },
  {
    name: "consumer with owner at the key limit",
    scenario: "approver",
    path: "/consumers/mobile-app",
    heading: "mobile-app",
  },
  {
    name: "consumer without an owner",
    scenario: "approver",
    path: "/consumers/internal-batch",
    heading: "internal-batch",
  },
  {
    name: "dialog edit owner and key limit",
    scenario: "approver",
    path: "/consumers/mobile-app",
    heading: "mobile-app",
    prepare: async (page) => {
      await request(page, /^Edit owner and Key limit of mobile-app$/).click();
      await expect(dialog(page)).toBeVisible();
    },
  },
  {
    name: "dialog edit owner refused",
    networkFailure: true,
    scenario: "approver",
    path: "/consumers/mobile-app",
    heading: "mobile-app",
    prepare: async (page) => {
      await request(page, /^Edit owner and Key limit of mobile-app$/).click();
      await dialog(page).getByLabel(/Owner/).fill("not an identity");
      await dialog(page).getByRole("button", { name: "Save" }).click();
      await expect(dialog(page).getByRole("alert").first()).toBeVisible();
    },
  },
];

/**
 * The page does not scroll sideways (a table scrolls inside its own region),
 * and on a phone the buttons that decide are inside the screen.
 */
async function checkLayout(page: Page) {
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow, "horizontal overflow of the page").toBeLessThanOrEqual(0);
}

for (const theme of themes) {
  test.describe(`${theme} theme, access requests`, () => {
    for (const screen of screens) {
      test(screen.name, async ({ page }) => {
        if (screen.networkFailure) {
          test.info().annotations.push({ type: "network-failure" });
        }
        await chooseTheme(page, theme);
        await open(page, screen.path, screen.scenario);
        await expect(
          page.getByRole("heading", { level: 1, name: screen.heading }),
        ).toBeVisible();
        await settle(page);
        expect(
          await page.evaluate(() => document.documentElement.dataset.theme),
        ).toBe(theme === "dark" ? "menta" : "menta-light");
        await screen.prepare?.(page);
        await checkLayout(page);
        await inspect(page, screen.name, theme, sizeOf(page));
      });
    }
  });
}

test.describe("requests on a phone", () => {
  test("Approve and Reject are reachable", async ({ page }) => {
    test.skip(sizeOf(page) !== "390", "only the narrow screen");
    await open(page, "/requests", "approver");
    await expect(
      page.getByRole("heading", { level: 1, name: "Requests" }),
    ).toBeVisible();
    await openRequest(page, "stock-sync", "inventory");
    const width = page.viewportSize()!.width;
    for (const verb of ["Approve", "Reject"]) {
      const button = request(page, new RegExp(`^${verb} `));
      await button.scrollIntoViewIfNeeded();
      const box = (await button.boundingBox())!;
      expect(box.x, `${verb} starts inside the screen`).toBeGreaterThanOrEqual(
        0,
      );
      expect(
        box.x + box.width,
        `${verb} ends inside the screen`,
      ).toBeLessThanOrEqual(width);
      // A target of 24 px at least (WCAG 2.5.8).
      expect(box.width).toBeGreaterThanOrEqual(24);
      expect(box.height).toBeGreaterThanOrEqual(24);
    }
  });
});
