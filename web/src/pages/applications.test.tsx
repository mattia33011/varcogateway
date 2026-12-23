// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { QueryClient } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type MockInstance,
} from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

// The client that the app creates, to look into its caches.
let client: QueryClient;
vi.mock("@/api/query-client", async (original) => {
  const module = await original<typeof import("@/api/query-client")>();
  return {
    ...module,
    createQueryClient: (...args: Parameters<typeof module.createQueryClient>) =>
      (client = module.createQueryClient(...args)),
  };
});

const logs = ["log", "info", "warn", "error", "debug"] as const;
let spies: MockInstance<(...args: unknown[]) => void>[];

beforeEach(() => {
  spies = logs.map((method) =>
    vi.spyOn(console, method).mockImplementation(() => {}),
  );
});
afterEach(() => vi.restoreAllMocks());

function open(
  scenario: MockScenario = "developer",
  change: (state: ReturnType<typeof createState>) => void = () => {},
  path = "/applications",
) {
  const state = createState(scenario);
  change(state);
  server.use(...createHandlers(state, { settleAfter: 60_000 }));
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return { state, router };
}

const pane = () =>
  screen.findByRole("region", { name: "List of your applications" });
const group = async (name: string) =>
  within(await within(await pane()).findByRole("list", { name })).getAllByRole(
    "link",
  );
/** Opens an application from the list, and gives what stands next to it. */
async function show(name: string) {
  const row = (await group("Yours")).find(
    (link) => link.getAttribute("href") === `/applications/${name}`,
  );
  await userEvent.click(row!);
  await screen.findByRole("heading", { level: 1, name });
  return within((await pane()).nextElementSibling as HTMLElement);
}
const dialog = () => screen.findByRole("dialog");

/** Everything a key value could be found in, outside the dialog that shows it. */
function wheres(value: string) {
  const found: string[] = [];
  const holds = (label: string, thing: unknown) =>
    JSON.stringify(thing)?.includes(value) && found.push(label);
  holds(
    "query cache",
    client
      .getQueryCache()
      .getAll()
      .map((query) => [query.queryKey, query.state]),
  );
  holds(
    "mutation cache",
    client
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
  );
  holds("local storage", { ...window.localStorage });
  holds("session storage", { ...window.sessionStorage });
  holds("address", window.location.href);
  holds("title", document.title);
  holds(
    "console",
    spies.map((spy) => spy.mock.calls),
  );
  return found;
}

function problem(status: number, code: string, title: string) {
  return HttpResponse.json(
    { status, code, title },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

describe("navigation", () => {
  it("lists My applications for a Developer, and it opens", async () => {
    open("developer", () => {}, "/apis");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const user = userEvent.setup();
    expect(within(nav).getAllByRole("link")).toHaveLength(2);
    await user.click(within(nav).getByRole("link", { name: "My apps" }));
    expect(
      await screen.findByRole("heading", { level: 1, name: "My applications" }),
    ).toBeInTheDocument();
  });

  it("gives an Operator neither the link nor the screen", async () => {
    const { router } = open("editor", () => {}, "/applications");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(
      within(nav).queryByRole("link", { name: "My apps" }),
    ).not.toBeInTheDocument();
    await waitFor(() => expect(router.state.location.pathname).toBe("/apis"));
  });
});

describe("the applications", () => {
  it("lists each application with its APIs and its state", async () => {
    open();
    expect((await group("Yours")).map((link) => link.textContent)).toEqual([
      "checkout-web inventory Waiting",
      "mobile-app orders Error",
      "partner-sync inventory No Key yet",
    ]);
    // Asked for and not decided yet, or rejected.
    expect(
      (await group("Waiting for an answer")).map((link) => link.textContent),
    ).toEqual(["orders For checkout-web Pending"]);
    expect((await group("Rejected")).map((link) => link.textContent)).toEqual([
      "shipping For partner-sync Rejected",
      "legacy For partner-sync Rejected",
    ]);
    // Other people's applications are not here.
    expect(document.body).not.toHaveTextContent("billing-portal");
  });

  it("says first what is left to do", async () => {
    open();
    const needs = within(
      await screen.findByRole("region", { name: "What needs you" }),
    );
    expect(needs.getAllByRole("link").map((link) => link.textContent)).toEqual([
      "mobile-app",
      "partner-sync",
    ]);
    expect(needs.getByText(/create your first Key/)).toBeInTheDocument();
  });

  it("shows the APIs, the Keys and the limit of an application", async () => {
    open();
    const checkout = await show("checkout-web");
    const apis = within(
      checkout.getByRole("list", { name: "APIs of checkout-web" }),
    );
    expect(apis.getByRole("link", { name: "inventory" })).toHaveAttribute(
      "href",
      "/apis/inventory",
    );
    expect(apis.getByText("orders, requested")).toBeInTheDocument();
    expect(checkout.getByText("2 of 5 Keys")).toBeInTheDocument();
    expect(checkout.queryByText(/Limit reached/)).not.toBeInTheDocument();
    const mobile = await show("mobile-app");
    expect(mobile.getByText("5 of 5 Keys")).toBeInTheDocument();
    expect(mobile.getByText(/^Limit reached: 5 of 5 Keys/)).toBeVisible();
  });

  it("searches applications and requests", async () => {
    const { router } = open();
    const user = userEvent.setup();
    await group("Yours");
    const search = screen.getByRole("searchbox", {
      name: "Find an application",
    });
    await user.type(search, "partner");
    expect(await group("Yours")).toHaveLength(1);
    expect(await group("Rejected")).toHaveLength(2);
    expect(router.state.location.search).toBe("?q=partner");
    await user.type(search, "-nothing");
    await screen.findByText("No application matches “partner-nothing”.");
    await user.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(await group("Yours")).toHaveLength(3);
  });

  it("shows its Keys in every state, without a value", async () => {
    open();
    await show("checkout-web");
    const keys = within(
      screen.getByRole("list", { name: "Keys of checkout-web" }),
    );
    expect(keys.getByText("vk_8f3aQ…")).toHaveAttribute(
      "data-key-status",
      "active",
    );
    expect(keys.getByText("vk_c91dX…")).toHaveAttribute(
      "data-key-status",
      "waiting",
    );
    expect(keys.getByText("vk_02beZ…")).toHaveAttribute(
      "data-key-status",
      "revoking",
    );
    expect(keys.getByText(/Revoking: confirmed once/)).toBeInTheDocument();
    expect(keys.getByText("Active")).toBeInTheDocument();
    expect(keys.getByText("Waiting")).toBeInTheDocument();
    expect(keys.getAllByText("Revoking").length).toBeGreaterThan(0);
    // The one being revoked cannot be revoked again.
    expect(
      keys.getByRole("button", { name: /Revoking key vk_02beZ/ }),
    ).toBeDisabled();
    // The Key in error of another application.
    const mobile = await show("mobile-app");
    expect(mobile.getAllByText("Error").length).toBeGreaterThan(0);
    expect(mobile.getByText(/ask an Operator/)).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/vk_[A-Za-z0-9]{12,}/);
  });

  it("asks to create the first Key when there is none", async () => {
    open();
    const view = await show("partner-sync");
    expect(
      view.getByRole("button", {
        name: "Create your first Key for partner-sync",
      }),
    ).toHaveTextContent("Create your first Key");
    expect(view.getByText(/One step left: create your Key/)).toBeVisible();
  });

  it("says when there is no application at the address", async () => {
    open("developer", () => {}, "/applications/billing-portal");
    expect(
      await screen.findByRole("heading", {
        name: "You have no application with this name",
      }),
    ).toBeInTheDocument();
  });
});

describe("Create Key", () => {
  it("shows the value once, in the one-time panel, and then not again", async () => {
    open();
    const user = userEvent.setup();
    await user.click(
      (await show("checkout-web")).getByRole("button", {
        name: "Create Key for checkout-web",
      }),
    );
    const form = within(await dialog());
    await user.type(form.getByLabelText("Note (optional)"), "Laptop");
    await user.click(form.getByRole("button", { name: "Create key" }));
    const shown = within(await dialog());
    const value = (await shown.findByLabelText("Key value")).textContent;
    expect(value).toMatch(/^vk_[A-Z0-9]{64}$/);
    expect(
      shown.getByRole("region", { name: "Key shown once" }),
    ).toHaveTextContent("Shown once.");
    expect(shown.getByRole("alert")).toHaveTextContent(
      "This is the only time you see it",
    );
    // Not in the caches, the storage, the address, the title or a log, while
    // it is on screen.
    expect(wheres(value)).toEqual([]);

    await user.click(shown.getByRole("button", { name: "Copy key" }));
    expect(await navigator.clipboard.readText()).toBe(value);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await user.click(shown.getByRole("button", { name: "Done" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    // Gone from the DOM, and the new Key is in the list with its prefix.
    expect(document.body.textContent).not.toContain(value);
    expect(wheres(value)).toEqual([]);
    expect(await screen.findByText("3 of 5 Keys")).toBeInTheDocument();
    // The new Key shows by its prefix, never by its value.
    expect(
      await screen.findByText(`${value.slice(0, 8)}…`),
    ).toBeInTheDocument();
  });

  it("is unavailable at the limit, with the reason", async () => {
    open();
    const button = (await show("mobile-app")).getByRole("button", {
      name: "Create Key for mobile-app",
    });
    expectUnavailable(button, /Key limit reached: 5 of 5 Keys\. Revoke one/);
    const user = userEvent.setup();
    await user.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("does not count a Key being revoked, so the new one comes before revoking the old", async () => {
    open("developer", (state) => {
      const mobile = state.consumers.find(({ name }) => name === "mobile-app")!;
      mobile.keys[0]!.status = "revoking";
    });
    const row = await show("mobile-app");
    expect(row.getByText("4 of 5 Keys")).toBeInTheDocument();
    expect(
      row.getByRole("button", { name: "Create Key for mobile-app" }),
    ).not.toHaveAttribute("aria-disabled");
  });

  it("says why when the application has no Access yet", async () => {
    open("developer", (state) => {
      state.consumers.find(({ name }) => name === "partner-sync")!.apis = [];
    });
    expectUnavailable(
      (await show("partner-sync")).getByRole("button", {
        name: "Create Key for partner-sync",
      }),
      /no Access yet/,
    );
  });

  it.each([
    [
      "keyLimitReached",
      409,
      /at its Key limit\. Revoke a Key first: one that is being revoked does not count/,
    ],
    ["notOwner", 403, /This application is not yours/],
  ])("shows %s in clear words", async (code, status, words) => {
    open();
    server.use(
      http.post("/api/v1/consumers/:name/keys", () =>
        problem(status, code, "Refused by the server."),
      ),
    );
    const user = userEvent.setup();
    await user.click(
      (await show("checkout-web")).getByRole("button", {
        name: "Create Key for checkout-web",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Create key" }),
    );
    expect(await within(await dialog()).findByText(words)).toBeInTheDocument();
    // Still the form: no value, and it can be closed.
    expect(screen.queryByLabelText("Key value")).not.toBeInTheDocument();
    await user.click(
      within(await dialog()).getByRole("button", { name: "Cancel" }),
    );
  });
});

describe("Revoke", () => {
  async function ask(user: ReturnType<typeof userEvent.setup>) {
    await show("checkout-web");
    await user.click(
      await screen.findByRole("button", {
        name: "Revoke key vk_8f3aQ of checkout-web",
      }),
    );
    return within(await dialog());
  }

  it("asks first, then shows the Key as being revoked", async () => {
    open();
    const user = userEvent.setup();
    const confirm = await ask(user);
    expect(
      screen.getByRole("dialog", { name: "Revoke key vk_8f3aQ…?" }),
    ).toBeInTheDocument();
    // Cancel changes nothing.
    await user.click(confirm.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByText("2 of 5 Keys")).toBeInTheDocument();

    await user.click(
      screen.getByRole("button", {
        name: "Revoke key vk_8f3aQ of checkout-web",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Revoke key" }),
    );
    const keys = within(
      screen.getByRole("list", { name: "Keys of checkout-web" }),
    );
    await waitFor(() =>
      expect(keys.getByText("vk_8f3aQ…")).toHaveAttribute(
        "data-key-status",
        "revoking",
      ),
    );
    // It no longer counts for the limit.
    expect(await screen.findByText("1 of 5 Keys")).toBeInTheDocument();
  });

  it("explains a Key that is not the person's", async () => {
    open();
    server.use(
      http.delete("/api/v1/consumers/:name/keys/:id", () =>
        problem(403, "notOwner", "Not yours."),
      ),
    );
    const user = userEvent.setup();
    const confirm = await ask(user);
    await user.click(confirm.getByRole("button", { name: "Revoke key" }));
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The Key was not revoked");
    expect(alert).toHaveTextContent("This application is not yours");
  });
});

describe("the requests of an application", () => {
  const requestsOf = (name: string) =>
    within(screen.getByRole("list", { name: `Requests of ${name}` }));

  it("shows the pending and rejected ones, with the reason of a rejection", async () => {
    open();
    await show("partner-sync");
    const items = requestsOf("partner-sync").getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent(
      /^shipping“Shipping is internal for now\..*Rejected on \w{3} \d+, \d{4}Ask again$/,
    );
    expect(
      requestsOf("partner-sync").getByRole("link", {
        name: "Ask again for shipping",
      }),
    ).toHaveAttribute("href", "/apis/shipping");
    // Decided as approved or withdrawn: not here.
    expect(document.body).not.toHaveTextContent("old-batch");
    expect(
      screen.queryByRole("button", { name: /^Withdraw request of/ }),
    ).not.toBeInTheDocument();
    await show("checkout-web");
    expect(
      requestsOf("checkout-web").getAllByRole("button", {
        name: /^Withdraw request of/,
      }),
    ).toHaveLength(1);
  });

  it("opens the application a request is for, also before it exists", async () => {
    open("developer", (state) => {
      state.requests.find(
        ({ application, state }) =>
          application === "checkout-web" && state === "pending",
      )!.application = "brand-new";
    });
    const user = userEvent.setup();
    await user.click((await group("Waiting for an answer"))[0]!);
    await screen.findByRole("heading", { level: 1, name: "brand-new" });
    expect(screen.getByText(/It is waiting for an answer/)).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Create/ })).toBeNull();
    expect(requestsOf("brand-new").getByText("orders")).toBeInTheDocument();
  });

  it("withdraws a pending request after asking", async () => {
    open();
    const user = userEvent.setup();
    await show("checkout-web");
    const requests = requestsOf("checkout-web");
    const trigger = requests.getByRole("button", {
      name: "Withdraw request of checkout-web for orders",
    });
    await user.click(trigger);
    const confirm = within(await dialog());
    await user.click(confirm.getByRole("button", { name: "Cancel" }));
    expect(trigger).toBeEnabled();
    await user.click(trigger);
    await user.click(
      within(await dialog()).getByRole("button", { name: "Withdraw request" }),
    );
    // Accepted, and applied a moment later: it says so meanwhile.
    expect(
      await requests.findByRole("button", {
        name: "Withdrawing request of checkout-web for orders",
      }),
    ).toBeDisabled();
    expect((await group("Waiting for an answer"))[0]).toHaveTextContent(
      /Withdrawing$/,
    );
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says that a request was already decided", async () => {
    open();
    server.use(
      http.post("/api/v1/requests/:id/withdraw", () =>
        problem(409, "alreadyDecided", "Already decided."),
      ),
    );
    const user = userEvent.setup();
    await show("checkout-web");
    await user.click(
      await screen.findByRole("button", {
        name: "Withdraw request of checkout-web for orders",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Withdraw request" }),
    );
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The request was not withdrawn");
    expect(alert).toHaveTextContent("already decided");
  });

  it("says when nothing is pending or rejected", async () => {
    open("developer", (state) => {
      state.requests = state.requests.filter(
        ({ state: outcome }) => outcome !== "pending" && outcome !== "rejected",
      );
    });
    await show("checkout-web");
    expect(
      await screen.findByText(/No request is waiting for a decision/),
    ).toBeInTheDocument();
  });

  it("says when the requests could not be read, and keeps the applications", async () => {
    let fail = true;
    const state = createState("developer");
    server.use(
      http.get("/api/v1/requests", () =>
        fail ? problem(503, "clusterUnavailable", "No cluster.") : undefined,
      ),
      ...createHandlers(state),
    );
    render(
      <App
        router={createMemoryRouter(routes, {
          initialEntries: ["/applications"],
        })}
      />,
    );
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Your requests could not be read");
    expect(await group("Yours")).toHaveLength(3);
    fail = false;
    await userEvent.click(
      within(alert).getByRole("button", { name: "Try again" }),
    );
    expect(await group("Rejected")).toHaveLength(2);
  });
});

describe("states of the screen", () => {
  it("shows a loading state, then an error that can be retried", async () => {
    let fail = true;
    const state = createState("developer");
    server.use(
      http.get("/api/v1/me/applications", () =>
        fail
          ? problem(503, "clusterUnavailable", "No cluster.")
          : HttpResponse.json({ items: [] }),
      ),
      ...createHandlers(state),
    );
    render(
      <App
        router={createMemoryRouter(routes, {
          initialEntries: ["/applications"],
        })}
      />,
    );
    expect(
      await screen.findByText("Loading applications…"),
    ).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The applications could not be read");
    fail = false;
    await userEvent.click(
      within(alert).getByRole("button", { name: "Try again" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("alert")).not.toBeInTheDocument(),
    );
  });

  it("points to the catalog and to the email of the login when there is nothing", async () => {
    open("developer", (state) => {
      state.consumers = state.consumers.filter(
        ({ owner }) => owner !== state.me.user,
      );
      state.requests = [];
    });
    const empty = await screen.findByRole("heading", {
      name: "No applications yet.",
    });
    const box = within(empty.parentElement!);
    expect(box.getByRole("link", { name: "the catalog" })).toHaveAttribute(
      "href",
      "/apis",
    );
    expect(
      box.getByText(/tied to the email of your login/),
    ).toBeInTheDocument();
    expect(box.getByText(/ask an Operator to assign them/)).toBeInTheDocument();
    expect(within(await pane()).queryByRole("list")).not.toBeInTheDocument();
  });

  it("keeps the requests when there is no application yet", async () => {
    open("developer", (state) => {
      state.consumers = state.consumers.filter(
        ({ owner }) => owner !== state.me.user,
      );
    });
    expect(
      await screen.findByRole("heading", { name: "No applications yet." }),
    ).toBeInTheDocument();
    expect(await group("Waiting for an answer")).toHaveLength(1);
  });
});
