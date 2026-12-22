// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect, type Locator, type Page } from "@playwright/test";

import { open, sizeOf, test } from "./support";

/**
 * Moves the focus with Tab, as a person does, until `target` has it. Fails
 * when it is not reached: a control the keyboard cannot reach is a defect.
 */
async function tabTo(page: Page, target: Locator, limit = 100) {
  for (let step = 0; step < limit; step += 1) {
    if (
      await target.evaluate((element) => element === document.activeElement)
    ) {
      return;
    }
    await page.keyboard.press("Tab");
  }
  throw new Error(`The keyboard did not reach ${target.toString()}`);
}

/** Focus with Tab, then activate with Enter. */
async function press(page: Page, target: Locator) {
  await tabTo(page, target);
  await page.keyboard.press("Enter");
}

/** Focus a field with Tab and type into it. */
async function typeInto(page: Page, field: Locator, text: string) {
  await tabTo(page, field);
  await page.keyboard.type(text);
}

/**
 * Focus a native select with Tab and type the start of an option (type-ahead
 * works the same on every platform; ArrowDown opens the list on macOS).
 */
async function choose(
  page: Page,
  select: Locator,
  text: string,
  value: string,
) {
  await tabTo(page, select);
  await page.keyboard.type(text);
  await expect(select).toHaveValue(value);
}

test.describe("keyboard only", () => {
  test("create an API, deploy it, add a Key and revoke it", async ({
    page,
  }) => {
    // The only thing done with the pointer-free API of the page: the address.
    await open(page, "/apis");
    await expect(
      page.getByRole("heading", { level: 1, name: "APIs" }),
    ).toBeVisible();

    // Create: the button, the dialog, the name, Enter.
    await press(page, page.getByRole("button", { name: "New API" }).first());
    const dialog = page.getByRole("dialog", { name: "New API" });
    await expect(dialog).toBeVisible();
    // The dialog takes the focus; the field is the first stop.
    await typeInto(page, dialog.getByLabel("Name"), "bookings");
    await page.keyboard.press("Enter");
    await expect(
      page.getByRole("heading", { level: 1, name: "bookings" }),
    ).toBeVisible();
    await expect(page).toHaveURL(/\/apis\/bookings$/);
    // The new page's title takes the focus, so the keyboard starts there.
    await expect(
      page.getByRole("heading", { level: 1, name: "bookings" }),
    ).toBeFocused();

    // Configure: the Configuration tab, then each field in turn.
    await press(
      page,
      page
        .getByRole("navigation", { name: "Sections of the API" })
        .getByRole("link", { name: "Configuration" }),
    );
    const form = page.getByRole("form", { name: "Configuration" });
    await expect(form).toBeVisible();
    await choose(
      page,
      form.getByLabel("Gateway"),
      "gateways/pub",
      "gateways/public",
    );
    await choose(
      page,
      form.getByLabel("Host"),
      "api.example.com",
      "api.example.com",
    );
    await typeInto(
      page,
      form.getByRole("textbox", { name: "Path prefix", exact: true }),
      "/bookings",
    );
    await typeInto(
      page,
      form.getByRole("combobox", { name: "Service namespace", exact: true }),
      "shop",
    );
    await typeInto(
      page,
      form.getByRole("combobox", { name: "Service name", exact: true }),
      "orders",
    );
    await typeInto(
      page,
      form.getByRole("combobox", { name: "Service port", exact: true }),
      "8080",
    );
    await press(page, form.getByRole("button", { name: "Save draft" }));
    await expect(form.getByText("Draft saved.")).toBeVisible();

    // Deploy.
    await press(page, page.getByRole("button", { name: "Deploy" }).first());
    await expect(page.getByText("Ready", { exact: true }).first()).toBeVisible({
      timeout: 15_000,
    });

    // Add a Key: it creates a Consumer with the first key, shown once.
    await press(
      page,
      page
        .getByRole("navigation", { name: "Sections of the API" })
        .getByRole("link", { name: "Access" }),
    );
    await press(page, page.getByRole("button", { name: "Add key" }).first());
    const issue = page.getByRole("dialog");
    await expect(issue).toBeVisible();
    await typeInto(
      page,
      issue.getByLabel("Name of the Consumer"),
      "mobile-app",
    );
    await page.keyboard.press("Enter");
    await expect(issue.getByLabel("Key value")).toBeVisible();
    await press(page, issue.getByRole("button", { name: "Done" }));
    await expect(issue).toBeHidden();

    // Revoke it: the button, the question, the confirmation.
    await expect(
      page.getByRole("heading", { name: "mobile-app" }),
    ).toBeVisible();
    await press(
      page,
      page.getByRole("button", { name: /^Revoke key .* of mobile-app$/ }),
    );
    const ask = page.getByRole("dialog");
    await expect(ask).toBeVisible();
    await press(page, ask.getByRole("button", { name: "Revoke key" }));
    await expect(ask).toBeHidden();
    await expect(
      page.getByRole("button", { name: /^Revoking key .* of mobile-app$/ }),
    ).toBeVisible();
  });
});

test.describe("keyboard only, access requests", () => {
  // The mocked state is lost when the scenario changes, so each person starts
  // from the example data: Dana's request below is not the one Omar approves,
  // and the application whose first Key she creates is the example one that
  // an approval leaves behind (approved, no Key yet). What the mock does for
  // an approval is `decide`: after a delay the request is `approved` and the
  // application exists with its Access; the controller does not run.
  test("ask for access, approve it, create the Key and revoke it", async ({
    page,
  }) => {
    // The Developer asks for access in the catalog.
    await open(page, "/apis", "developer");
    await expect(
      page.getByRole("heading", { level: 1, name: "APIs" }),
    ).toBeVisible();
    await press(
      page,
      page.getByRole("button", { name: "Request access on notifications" }),
    );
    const ask = page.getByRole("dialog", {
      name: "Request access to notifications",
    });
    await expect(ask).toBeVisible();
    await typeInto(page, ask.getByLabel("Application name"), "alerts-panel");
    await typeInto(page, ask.getByLabel(/^Reason/), "Show alerts to support.");
    await press(page, ask.getByRole("button", { name: "Send request" }));
    await expect(ask).toBeHidden();
    await expect(page.getByText("Request sent")).toBeVisible();

    // The approver decides in Requests.
    await open(page, "/requests", "approver");
    await expect(
      page.getByRole("heading", { level: 1, name: "Requests" }),
    ).toBeVisible();
    await press(
      page,
      page.getByRole("button", { name: "Approve checkout-web on orders" }),
    );
    const decide = page.getByRole("dialog");
    await expect(decide).toBeVisible();
    await press(page, decide.getByRole("button", { name: "Approve" }));
    await expect(decide).toBeHidden();
    // The mock applies the decision a few seconds later.
    await press(
      page,
      page
        .getByRole("group", { name: "Filter" })
        .getByRole("button", { name: /^Approved/ }),
    );
    await expect(
      page
        .getByRole("row")
        .filter({ hasText: "checkout-web" })
        .filter({ hasText: "orders" })
        .filter({ hasText: "Approved" })
        .first(),
    ).toBeVisible({ timeout: 20_000 });

    // The Developer creates the Key of an approved application: shown once.
    await open(page, "/applications", "developer");
    await expect(
      page.getByRole("heading", { level: 1, name: "My applications" }),
    ).toBeVisible();
    await press(
      page,
      page.getByRole("button", {
        name: "Create your first Key for partner-sync",
      }),
    );
    const issue = page.getByRole("dialog");
    await expect(issue).toBeVisible();
    await typeInto(page, issue.getByLabel(/Note/), "Laptop of Dana");
    await page.keyboard.press("Enter");
    const value = issue.getByLabel("Key value");
    await expect(value).toBeVisible();
    const shown = await value.inputValue().catch(() => value.textContent());
    expect(shown).toMatch(/^vk_/);
    await press(page, issue.getByRole("button", { name: "Done" }));
    await expect(issue).toBeHidden();
    // Gone for good: the page keeps nothing of the value.
    expect(await page.locator("body").innerText()).not.toContain(shown);

    // She revokes it: the row, the button, the question, the confirmation.
    await press(
      page,
      page.getByRole("button", { name: "partner-sync", exact: true }),
    );
    await press(
      page,
      page.getByRole("button", { name: /^Revoke key .* of partner-sync$/ }),
    );
    const sure = page.getByRole("dialog");
    await expect(sure).toBeVisible();
    await press(page, sure.getByRole("button", { name: "Revoke key" }));
    await expect(sure).toBeHidden();
    await expect(
      page.getByRole("button", { name: /^Revoking key .* of partner-sync$/ }),
    ).toBeVisible();
  });
});

test.describe("theme menu", () => {
  test("the theme is chosen and kept with the keyboard", async ({ page }) => {
    // Below the breakpoint the menu lives in the drawer of the sidebar.
    test.skip(sizeOf(page) !== "1280", "the sidebar is a drawer on a phone");
    await open(page, "/apis");
    await expect(
      page.getByRole("heading", { level: 1, name: "APIs" }),
    ).toBeVisible();
    await press(page, page.getByRole("button", { name: /^Theme/ }));
    await expect(page.getByRole("menu")).toBeVisible();
    // The menu takes the focus on one of its items; Home and one ArrowDown reach Dark.
    await expect(page.getByRole("menuitemradio").first()).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() => document.activeElement?.getAttribute("role")),
      )
      .toBe("menuitemradio");
    await page.keyboard.press("Home");
    await page.keyboard.press("ArrowDown");
    await expect(
      page.getByRole("menuitemradio", { name: "Dark" }),
    ).toBeFocused();
    await page.keyboard.press("Enter");
    // Whatever the system says, the choice of the menu wins and is stored.
    await expect
      .poll(() =>
        page.evaluate(() => window.localStorage.getItem("varco-theme")),
      )
      .toBe("dark");
    await expect(page.locator("html")).toHaveAttribute("data-theme", "menta");
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "menta");
  });
});
