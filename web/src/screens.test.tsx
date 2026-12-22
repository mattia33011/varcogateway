// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function open(path: string, scenario: MockScenario = "editor") {
  server.use(...createHandlers(createState(scenario)));
  render(
    <App router={createMemoryRouter(routes, { initialEntries: [path] })} />,
  );
}

// The accessible name, without the count that follows a link of the sidebar.
const label = (element: Element) =>
  (
    element.getAttribute("aria-label") ??
    (element as HTMLInputElement).labels?.[0]?.textContent ??
    element.textContent ??
    ""
  )
    .trim()
    .replace(/\d+$/, "");

/** The names of what takes the focus on each Tab, from the first one. */
async function tabOrder(
  user: ReturnType<typeof userEvent.setup>,
  stops: number,
) {
  const seen: string[] = [];
  for (let stop = 0; stop < stops; stop += 1) {
    await user.tab();
    seen.push(label(document.activeElement ?? document.body));
  }
  return seen;
}

beforeEach(() => {
  window.localStorage.clear();
});

describe("the keyboard order of the screens", () => {
  it("goes through the skip link, the sidebar, the page and the table on History", async () => {
    open("/history");
    await screen.findByRole("table", { name: "History" });
    const user = userEvent.setup();
    expect(await tabOrder(user, 13)).toEqual([
      "Skip to content",
      "APIs",
      "Consumers",
      "History",
      "Requests",
      "Theme: System",
      "Sign out",
      // Hidden on a wide screen by its style, which jsdom does not apply.
      "Toggle Sidebar",
      "Refresh",
      "Resource type",
      "Resource name",
      "Filter",
      "History table",
    ]);
  });

  it("goes through the skip link, the two links of a Developer, the filters and the table of the catalog", async () => {
    open("/apis", "developer");
    await screen.findByRole("table", { name: /^APIs you can see/ });
    const user = userEvent.setup();
    expect(await tabOrder(user, 12)).toEqual([
      "Skip to content",
      "APIs",
      "My applications",
      "Theme: System",
      "Sign out",
      // Hidden on a wide screen by its style, which jsdom does not apply.
      "Toggle Sidebar",
      "Search APIs",
      "All ",
      "Has access ",
      "Pending ",
      "Can request ",
      "APIs table",
    ]);
  });

  it("goes through the sidebar, the table, the Key buttons and the requests of My applications", async () => {
    open("/applications", "developer");
    await screen.findByRole("table", { name: /^Your applications/ });
    await screen.findByRole("table", { name: /^Your access requests/ });
    const user = userEvent.setup();
    expect(await tabOrder(user, 10)).toEqual([
      "Skip to content",
      "APIs",
      "My applications",
      "Theme: System",
      "Sign out",
      // Hidden on a wide screen by its style, which jsdom does not apply.
      "Toggle Sidebar",
      "Applications table",
      "checkout-web",
      "Create Key for checkout-web",
      "mobile-app",
    ]);
  });

  it("goes through the sidebar, the filters and the buttons of the requests", async () => {
    open("/requests", "approver");
    await screen.findByRole("table", { name: /^Requests for access/ });
    const user = userEvent.setup();
    // Skip link, four links, theme, sign out and the sidebar toggle, then the page.
    const order = await tabOrder(user, 16);
    expect(order.slice(0, 5)).toEqual([
      "Skip to content",
      "APIs",
      "Consumers",
      "History",
      "Requests",
    ]);
    expect(order.slice(8, 14)).toEqual([
      "Search requests",
      "Pending ",
      "Approved ",
      "Rejected ",
      "Withdrawn ",
      "All ",
    ]);
    // The first row: its decision is the next thing the keyboard reaches.
    expect(order.slice(14, 16)).toEqual([
      "Approve stock-sync on inventory",
      "Reject stock-sync on inventory",
    ]);
  });

  it("reaches Edit on the page of a Consumer before its Keys", async () => {
    open("/consumers/web-shop");
    await screen.findByRole("region", { name: "Owner and Key limit" });
    const user = userEvent.setup();
    const order = await tabOrder(user, 14);
    const edit = order.indexOf("Edit owner and Key limit of web-shop");
    expect(edit).toBeGreaterThan(-1);
    expect(edit).toBeLessThan(order.indexOf("Create Key"));
  });

  it("leaves the table of History as one stop that scrolls, then the links of its rows", async () => {
    open("/history");
    const table = await screen.findByRole("region", { name: "History table" });
    expect(table).toHaveAttribute("tabindex", "0");
    const user = userEvent.setup();
    table.focus();
    await user.tab();
    expect(document.activeElement).toBe(within(table).getAllByRole("link")[0]);
  });

  it("reaches only Sign out on the No access screen", async () => {
    open("/apis", "no-access");
    await screen.findByRole("heading", { level: 1, name: "No access" });
    expect(await tabOrder(userEvent.setup(), 1)).toEqual(["Sign out"]);
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });

  it("reads the name and the groups of the login on the No access screen", async () => {
    open("/apis", "no-access");
    await screen.findByRole("heading", { level: 1, name: "No access" });
    expect(screen.getByText("oidc:guest@example.com")).toBeInTheDocument();
    const groups = within(screen.getByRole("list", { name: "Groups" }));
    expect(groups.getByText("oidc:staff")).toBeInTheDocument();
  });

  it("offers the way back on the not found page", async () => {
    open("/nothing/here");
    await screen.findByRole("heading", { level: 1, name: "Page not found" });
    const user = userEvent.setup();
    expect((await tabOrder(user, 9)).slice(6)).toEqual([
      "Sign out",
      "Toggle Sidebar",
      "Go to APIs",
    ]);
    expect(screen.getByRole("link", { name: "Go to APIs" })).toHaveAttribute(
      "href",
      "/apis",
    );
  });

  it("has the links of the pages that exist, and none for Gateway or Configuration", async () => {
    open("/apis");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getAllByRole("link").map(label)).toEqual([
      "APIs",
      "Consumers",
      "History",
      "Requests",
    ]);
  });
});

describe("the dialogs keep and give back the focus", () => {
  async function cycles(user: ReturnType<typeof userEvent.setup>) {
    const dialog = await screen.findByRole("dialog");
    for (let step = 0; step < 8; step += 1) {
      await user.tab();
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
    }
    await user.tab({ shift: true });
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
  }

  async function closes(
    user: ReturnType<typeof userEvent.setup>,
    trigger: HTMLElement,
  ) {
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    expect(trigger).toHaveFocus();
  }

  it("New API", async () => {
    open("/apis");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "New API" });
    await user.click(trigger);
    expect(await screen.findByLabelText("Name")).toHaveFocus();
    await cycles(user);
    await closes(user, trigger);
  });

  it("Grant access", async () => {
    open("/apis/orders?tab=access");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Grant access" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Grant access" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("Add key", async () => {
    open("/apis/orders?tab=access");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Add key" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Add key" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("Delete API, which asks for the name", async () => {
    open("/apis/orders?tab=advanced");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Delete API" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Delete orders?" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("the request for access", async () => {
    open("/apis", "developer");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: "Request for another application on inventory",
    });
    await user.click(trigger);
    expect(await screen.findByLabelText("Application name")).toHaveFocus();
    await cycles(user);
    await closes(user, trigger);
  });

  it("Edit the owner and Key limit of a Consumer", async () => {
    open("/consumers/web-shop");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: "Edit owner and Key limit of web-shop",
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Edit web-shop" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("Create Key of an application", async () => {
    open("/applications", "developer");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: "Create Key for checkout-web",
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "New key for checkout-web" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("the revoke confirmation of an application Key", async () => {
    open("/applications", "developer");
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "checkout-web" }),
    );
    const trigger = await screen.findByRole("button", {
      name: "Revoke key vk_8f3aQ of checkout-web",
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Revoke key vk_8f3aQ…?" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("the withdrawal of a request", async () => {
    open("/applications", "developer");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: "Withdraw request of checkout-web for orders",
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Withdraw this request?" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("the confirmation of a Consumer delete", async () => {
    open("/consumers/back-office");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: /^Delete the Consumer/,
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Delete back-office?" });
    await cycles(user);
    await closes(user, trigger);
  });
});
