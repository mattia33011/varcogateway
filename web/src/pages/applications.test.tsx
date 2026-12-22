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

const table = () => screen.findByRole("table", { name: /^Your applications/ });
const rowOf = async (name: string) => {
  const row = within(await table())
    .getByRole("rowheader", { name: new RegExp(`^${name}\\b`) })
    .closest("tr");
  return within(row!);
};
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
    await user.click(
      within(nav).getByRole("link", { name: "My applications" }),
    );
    expect(
      await screen.findByRole("heading", { level: 1, name: "My applications" }),
    ).toBeInTheDocument();
  });

  it("gives an Operator neither the link nor the screen", async () => {
    const { router } = open("editor", () => {}, "/applications");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(
      within(nav).queryByRole("link", { name: "My applications" }),
    ).not.toBeInTheDocument();
    await waitFor(() => expect(router.state.location.pathname).toBe("/apis"));
  });
});

describe("the applications", () => {
  it("shows each application with its APIs, Keys and limit", async () => {
    open();
    const checkout = await rowOf("checkout-web");
    expect(checkout.getByText("inventory")).toBeInTheDocument();
    // Asked for and not decided yet.
    expect(checkout.getByText("orders · requested")).toBeInTheDocument();
    expect(checkout.getByText("2 of 5 Keys")).toBeInTheDocument();
    expect(checkout.getByText("1 being revoked")).toBeInTheDocument();
    const mobile = await rowOf("mobile-app");
    expect(mobile.getByText("5 of 5 Keys")).toBeInTheDocument();
    expect(mobile.getByText("Limit reached")).toBeInTheDocument();
    // Other people's applications are not here.
    expect(screen.queryByText("billing-portal", { selector: "button" })).toBe(
      null,
    );
  });

  it("opens a row on its Keys in every state, without a value", async () => {
    open();
    const user = userEvent.setup();
    const checkout = await rowOf("checkout-web");
    const toggle = checkout.getByRole("button", { name: "checkout-web" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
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
    await user.click(
      (await rowOf("mobile-app")).getByRole("button", { name: "mobile-app" }),
    );
    expect(screen.getByText("Error")).toBeInTheDocument();
    expect(screen.getByText(/ask an Operator/)).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/vk_[A-Za-z0-9]{12,}/);
  });

  it("asks to create the first Key when there is none", async () => {
    open();
    const row = await rowOf("partner-sync");
    expect(
      row.getByRole("button", {
        name: "Create your first Key for partner-sync",
      }),
    ).toHaveTextContent("Create your first Key");
    expect(row.getByText("0 of 5 Keys")).toBeInTheDocument();
  });
});

describe("Create Key", () => {
  it("shows the value once, in the one-time panel, and then not again", async () => {
    open();
    const user = userEvent.setup();
    await user.click(
      (await rowOf("checkout-web")).getByRole("button", {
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
    ).toHaveTextContent("Shown once");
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
    expect(
      await (await rowOf("checkout-web")).findByText("3 of 5 Keys"),
    ).toBeInTheDocument();
    await user.click(
      (await rowOf("checkout-web")).getByRole("button", {
        name: "checkout-web",
      }),
    );
    // The new Key shows by its prefix, never by its value.
    expect(
      await screen.findByText(`${value.slice(0, 8)}…`),
    ).toBeInTheDocument();
  });

  it("is unavailable at the limit, with the reason", async () => {
    open();
    const button = (await rowOf("mobile-app")).getByRole("button", {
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
    const row = await rowOf("mobile-app");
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
      (await rowOf("partner-sync")).getByRole("button", {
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
      (await rowOf("checkout-web")).getByRole("button", {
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
    await user.click(
      (await rowOf("checkout-web")).getByRole("button", {
        name: "checkout-web",
      }),
    );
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

describe("My requests", () => {
  it("shows the pending and rejected requests, with the reason of a rejection", async () => {
    open();
    const requests = within(
      await screen.findByRole("table", { name: /^Your access requests/ }),
    );
    expect(requests.getAllByRole("row")).toHaveLength(4);
    const rejected = requests
      .getByRole("rowheader", { name: "shipping" })
      .closest("tr")!;
    expect(rejected).toHaveTextContent("Rejected");
    expect(rejected).toHaveTextContent(
      "Reason: “Shipping is internal for now.",
    );
    // Decided as approved or withdrawn: not here.
    expect(requests.queryByText("old-batch")).not.toBeInTheDocument();
    expect(
      requests.getAllByRole("button", { name: /^Withdraw request of/ }),
    ).toHaveLength(1);
  });

  it("withdraws a pending request after asking", async () => {
    open();
    const user = userEvent.setup();
    const requests = within(
      await screen.findByRole("table", { name: /^Your access requests/ }),
    );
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
    await table();
    expect(
      await screen.findByText(/No request is waiting for a decision/),
    ).toBeInTheDocument();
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
      await screen.findByText("Loading your applications…"),
    ).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Your applications could not be read");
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
      name: "No applications yet",
    });
    const box = within(empty.parentElement!);
    expect(box.getByRole("link", { name: "catalog" })).toHaveAttribute(
      "href",
      "/apis",
    );
    expect(
      box.getByText(/tied to the email of your login/),
    ).toBeInTheDocument();
    expect(box.getByText(/ask an Operator to assign them/)).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("keeps the requests when there is no application yet", async () => {
    open("developer", (state) => {
      state.consumers = state.consumers.filter(
        ({ owner }) => owner !== state.me.user,
      );
    });
    expect(
      await screen.findByRole("heading", { name: "No application yet" }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole("table", { name: /^Your access requests/ }),
    ).toBeInTheDocument();
  });
});
