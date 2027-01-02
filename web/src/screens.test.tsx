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

// The accessible name, without the count that follows a link of the rail.
const label = (element: Element) =>
  (
    element.getAttribute("aria-label") ??
    (element as HTMLInputElement).labels?.[0]?.textContent ??
    element.textContent ??
    ""
  )
    .trim()
    .replace(/\d+( waiting)?$/, "");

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
  it("goes through the skip link, the rail, the filter and the links on History", async () => {
    open("/history");
    await screen.findAllByRole("list", { name: /^History of / });
    const user = userEvent.setup();
    expect(await tabOrder(user, 16)).toEqual([
      "Skip to content",
      "Varco, home",
      "APIs",
      "Requests",
      "Consumers",
      "History",
      "Theme: System",
      "Sign out",
      "Varco v0.4.1, release notes",
      "Refresh",
      "Resource type",
      "Resource name",
      "Filter",
      // The first entry is about an API that was deleted: no link.
      "orders-next",
      "back-office",
      "orders",
    ]);
  });

  it("goes through the skip link, the two links of a Developer, the search and the list of the catalog", async () => {
    open("/apis", "developer");
    await screen.findByRole("list", { name: "You can call" });
    const user = userEvent.setup();
    expect(await tabOrder(user, 9)).toEqual([
      "Skip to content",
      "Varco, home",
      "APIs",
      "My apps",
      "Theme: System",
      "Sign out",
      "Find an API",
      expect.stringMatching(/^orders .*Granted$/),
      expect.stringMatching(/^catalog .*Public$/),
    ]);
  });

  it("goes through the rail, the list, then the Key buttons and the requests of an application", async () => {
    open("/applications/checkout-web", "developer");
    await screen.findByRole("list", { name: "Requests of checkout-web" });
    const user = userEvent.setup();
    const order = await tabOrder(user, 23);
    expect(order.slice(6, 8)).toEqual([
      "Find an application",
      expect.stringMatching(/^checkout-web /),
    ]);
    // The list has six rows, then the page begins.
    expect(order.slice(13)).toEqual([
      "← My applications",
      "Create Key for checkout-web",
      "inventory",
      "Replace key vk_8f3aQ of checkout-web",
      "Set expiry: key vk_8f3aQ of checkout-web",
      "Revoke key vk_8f3aQ of checkout-web",
      "Replace key vk_c91dX of checkout-web",
      "Set expiry: key vk_c91dX of checkout-web",
      "Revoke key vk_c91dX of checkout-web",
      "Withdraw request of checkout-web for orders",
    ]);
  });

  it("goes through the rail, the search, the list and the two answers of a request", async () => {
    open("/requests", "approver");
    await screen.findByRole("list", { name: "Waiting for you, oldest first" });
    await screen.findByRole("link", { name: /have access$|has access$/ });
    const user = userEvent.setup();
    // Skip link, the mark, four links, theme, sign out and version, then the page.
    const order = await tabOrder(user, 19);
    expect(order.slice(0, 6)).toEqual([
      "Skip to content",
      "Varco, home",
      "APIs",
      "Requests",
      "Consumers",
      "History",
    ]);
    expect(order.slice(9, 11)).toEqual([
      "Find by person, API or reason",
      expect.stringMatching(/^billing-portal /),
    ]);
    // Five to decide, the way to the answered, then the question.
    expect(order.slice(15)).toEqual([
      expect.stringMatching(/^Show \d+ answered$/),
      expect.stringMatching(/^\d+ Consumers? ha(ve|s) access$/),
      "Approve billing-portal on payments",
      "Reject billing-portal on payments",
    ]);
  });

  it("reaches Create Key first on the page of a Consumer, then its Keys, and Delete last", async () => {
    open("/consumers/web-shop");
    await screen.findByRole("list", { name: "Keys of web-shop" });
    const user = userEvent.setup();
    const order = await tabOrder(user, 22);
    const page = order.slice(order.indexOf("Create Key"));
    expect(page).toEqual([
      "Create Key",
      "Replace key vk_3fa9 of web-shop",
      "Set expiry: key vk_3fa9 of web-shop",
      "Revoke key vk_3fa9 of web-shop",
      "orders",
      "payments",
      "Edit owner and Key limit of web-shop",
      "Delete the Consumer web-shop",
    ]);
  });

  it("reaches only what helps on the No access screen", async () => {
    open("/apis", "no-access");
    await screen.findByRole("heading", { level: 1, name: "No access" });
    expect(await tabOrder(userEvent.setup(), 4)).toEqual([
      "Copy",
      "Your identity",
      "Try again",
      "Sign out",
    ]);
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });

  it("reads the name and the groups of the login on the No access screen", async () => {
    open("/apis", "no-access");
    await screen.findByRole("heading", { level: 1, name: "No access" });
    const identity = screen.getByLabelText("Your identity");
    expect(identity).toHaveTextContent("oidc:guest@example.com");
    expect(identity).toHaveTextContent("oidc:staff");
  });

  it("offers the way back on the not found page", async () => {
    open("/nothing/here");
    await screen.findByRole("heading", { level: 1, name: "Page not found" });
    const user = userEvent.setup();
    expect((await tabOrder(user, 10)).slice(7)).toEqual([
      "Sign out",
      "Varco v0.4.1, release notes",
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
      "Requests",
      "Consumers",
      "History",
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
    open("/apis/orders");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Grant access" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Grant access" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("Add key", async () => {
    open("/apis/orders");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Add key" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Add key" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("Delete API, which asks for the name", async () => {
    open("/apis/orders");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", { name: "Delete API" });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Delete orders?" });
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
    open("/applications/checkout-web", "developer");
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
    open("/applications/checkout-web", "developer");
    const user = userEvent.setup();
    const trigger = await screen.findByRole("button", {
      name: "Revoke key vk_8f3aQ of checkout-web",
    });
    await user.click(trigger);
    await screen.findByRole("dialog", { name: "Revoke key vk_8f3aQ…?" });
    await cycles(user);
    await closes(user, trigger);
  });

  it("the withdrawal of a request", async () => {
    open("/applications/checkout-web", "developer");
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
