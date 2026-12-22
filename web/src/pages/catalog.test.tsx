// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function open(
  path = "/apis",
  scenario: MockScenario = "developer",
  change: (state: ReturnType<typeof createState>) => void = () => {},
) {
  const state = createState(scenario);
  change(state);
  server.use(...createHandlers(state, { settleAfter: 60_000 }));
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return { state, router };
}

const table = () => screen.findByRole("table", { name: /^APIs you can see/ });
const rowOf = async (name: string) => {
  const row = within(await table())
    .getByRole("rowheader", { name: new RegExp(`^${name}\\b`) })
    .closest("tr");
  return within(row!);
};

async function startRequest(api: string, label = "Request access") {
  const user = userEvent.setup();
  await user.click(
    (await rowOf(api)).getByRole("button", { name: `${label} on ${api}` }),
  );
  const dialog = await screen.findByRole("dialog", {
    name: `Request access to ${api}`,
  });
  return { user, dialog: within(dialog) };
}

describe("navigation by level", () => {
  it("gives a Developer the APIs and My applications, and no Operator list", async () => {
    open();
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getAllByRole("link")).toHaveLength(2);
    expect(within(nav).getByRole("link", { name: "APIs" })).toBeInTheDocument();
    expect(
      within(nav).getByRole("link", { name: "My applications" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Read-only access")).not.toBeInTheDocument();
  });

  it("keeps the Operator navigation, without the catalog", async () => {
    open("/apis", "editor");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    await within(nav).findByRole("link", { name: "History" });
    expect(
      within(nav)
        .getAllByRole("link")
        .map((link) => link.textContent?.replace(/\d+$/, "")),
    ).toEqual(["APIs", "Consumers", "History", "Requests"]);
    expect(
      await screen.findByRole("heading", { level: 1, name: "APIs" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("table", { name: /^APIs you can see/ }),
    ).not.toBeInTheDocument();
  });

  it.each(["/consumers", "/history", "/apis/orders", "/consumers/mobile-app"])(
    "sends a Developer from %s back to the catalog",
    async (path) => {
      const { router } = open(path);
      await table();
      expect(router.state.location.pathname).toBe("/apis");
    },
  );

  it("does not ask a Developer for the Operator lists", async () => {
    const asked: string[] = [];
    server.events.on("request:start", ({ request }) => {
      asked.push(new URL(request.url).pathname);
    });
    open();
    await table();
    server.events.removeAllListeners();
    expect(asked).not.toContain("/api/v1/apis");
    expect(asked).not.toContain("/api/v1/consumers");
  });
});

describe("the catalog", () => {
  it("lists the APIs the person sees, with protection and rate limit", async () => {
    open();
    const orders = await rowOf("orders");
    expect(orders.getByText("Protected")).toBeInTheDocument();
    expect(orders.getByText(/^\d+ \/ (s|min)$/)).toBeInTheDocument();
    // What the person does not see is not listed.
    expect(
      within(await table()).queryByRole("rowheader", { name: /^weather/ }),
    ).not.toBeInTheDocument();
  });

  it("shows the state of each application, with the reason and date", async () => {
    open();
    const inventory = await rowOf("inventory");
    const list = inventory.getByRole("list", {
      name: "Your applications on inventory",
    });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(within(list).getAllByText(/^Granted/)).toHaveLength(2);

    const orders = await rowOf("orders");
    expect(orders.getByText("checkout-web")).toBeInTheDocument();
    expect(orders.getByText(/^Pending/)).toBeInTheDocument();

    const shipping = await rowOf("shipping");
    expect(shipping.getByText(/^Rejected/)).toHaveTextContent(
      /^Rejected · \w{3} \d+, \d{4}$/,
    );
    expect(shipping.getByText(/Shipping is internal for now/)).toBeVisible();
    expect(
      shipping.getByRole("button", {
        name: "Request again on shipping",
      }),
    ).toBeInTheDocument();
  });

  it("offers another application where one already exists", async () => {
    open();
    expect(
      (await rowOf("inventory")).getByRole("button", {
        name: "Request for another application on inventory",
      }),
    ).toBeInTheDocument();
  });

  it("says that a Public API needs no Key and gives it no button", async () => {
    open("/apis", "developer", (state) => {
      state.visibleApis = [...(state.visibleApis ?? []), "weather"];
      const weather = state.apis.find(({ name }) => name === "weather")!;
      weather.deployedSpec = {
        ...(weather.deployedSpec ?? weather.draft),
        protection: "public",
      };
      weather.deployed = true;
    });
    const weather = await rowOf("weather");
    expect(weather.getByText("Public: no Key needed")).toBeInTheDocument();
    expect(weather.queryByRole("button")).not.toBeInTheDocument();
  });

  it("keeps the button of an API being retired, unavailable and with its reason", async () => {
    open("/apis", "developer", (state) => {
      const legacy = state.apis.find(({ name }) => name === "legacy")!;
      legacy.deployedSpec = {
        ...(legacy.deployedSpec ?? legacy.draft),
        protection: "protected",
      };
    });
    const legacy = await rowOf("legacy");
    const button = legacy.getByRole("button", {
      name: "Request again on legacy",
    });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(legacy.getByText(/being retired/, { selector: "p" })).toBeVisible();
    const user = userEvent.setup();
    await user.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    // The keyboard reaches it all the same.
    button.focus();
    expect(button).toHaveFocus();
  });

  it("filters and searches, and keeps them in the address", async () => {
    const { router } = open();
    const user = userEvent.setup();
    await table();
    const filter = screen.getByRole("group", { name: "Filter" });
    await user.click(within(filter).getByRole("button", { name: /Pending/ }));
    expect(router.state.location.search).toBe("?filter=pending");
    const rows = within(await table()).getAllByRole("rowheader");
    expect(rows).toHaveLength(1);
    expect(rows[0]).toHaveTextContent("orders");

    await user.click(within(filter).getByRole("button", { name: /^All/ }));
    await user.type(screen.getByRole("searchbox"), "nothing-like-this");
    await screen.findByRole("heading", { name: "No APIs match" });
    await user.click(
      screen.getByRole("button", { name: "Clear search and filter" }),
    );
    await table();
    expect(router.state.location.search).toBe("");
  });

  it("shows the empty state", async () => {
    open("/apis", "developer", (state) => {
      state.visibleApis = ["no-such-api"];
    });
    expect(
      await screen.findByRole("heading", { name: "No APIs to show yet" }),
    ).toBeInTheDocument();
  });

  it("shows the loading state, then the list", async () => {
    open();
    expect(await screen.findByText("Loading APIs…")).toBeInTheDocument();
    await table();
    expect(screen.queryByText("Loading APIs…")).not.toBeInTheDocument();
  });

  it("shows the error state and reads again on request", async () => {
    let fail = true;
    const state = createState("developer");
    server.use(
      http.get("/api/v1/catalog", () =>
        fail
          ? HttpResponse.json(
              { status: 503, code: "clusterUnavailable", title: "No cluster." },
              {
                status: 503,
                headers: { "Content-Type": "application/problem+json" },
              },
            )
          : HttpResponse.json({ items: [] }),
      ),
      ...createHandlers(state),
    );
    const router = createMemoryRouter(routes, { initialEntries: ["/apis"] });
    render(<App router={router} />);
    await screen.findByRole("heading", { name: "The APIs could not be read" });
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByRole("heading", { name: "No APIs to show yet" });
  });
});

describe("the request", () => {
  it("sends it, closes the dialog, gives the focus back and says so", async () => {
    const { state } = open();
    const { user, dialog } = await startRequest(
      "orders",
      "Request for another application",
    );
    // The name is checked as it is typed.
    await user.type(dialog.getByLabelText("Application name"), "Bad_Name");
    expect(await dialog.findByRole("alert")).toHaveTextContent(/lowercase/i);
    await user.clear(dialog.getByLabelText("Application name"));
    await user.type(dialog.getByLabelText("Application name"), "stock-board");
    await waitFor(() =>
      expect(dialog.queryByRole("alert")).not.toBeInTheDocument(),
    );
    await user.type(dialog.getByLabelText(/Reason/), "Wall display.");
    await user.click(dialog.getByRole("button", { name: "Send request" }));

    const notice = await screen.findByRole("status", { name: "Request sent" });
    expect(notice).toHaveTextContent("stock-board");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(
      state.requests.find(({ application }) => application === "stock-board"),
    ).toMatchObject({ apiName: "orders", reason: "Wall display." });
    // Read again: the new application is pending in the row.
    const orders = await rowOf("orders");
    await waitFor(() => expect(orders.getByText("stock-board")).toBeVisible());
    expect(
      orders.getByRole("button", {
        name: "Request for another application on orders",
      }),
    ).toHaveFocus();
  });

  it("checks the length of the name and of the reason", async () => {
    open();
    const { user, dialog } = await startRequest(
      "orders",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "a".repeat(64));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      "Use at most 63 characters.",
    );
    await user.clear(dialog.getByLabelText("Application name"));
    await user.type(dialog.getByLabelText("Application name"), "fine");
    await user.click(dialog.getByLabelText(/Reason/));
    await user.paste("x".repeat(501));
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      "Use at most 500 characters.",
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("asks for a name before sending", async () => {
    open();
    const { user, dialog } = await startRequest(
      "orders",
      "Request for another application",
    );
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent("Enter a name.");
    expect(dialog.getByLabelText("Application name")).toHaveFocus();
  });

  it("traps the focus in the dialog and gives it back on Escape", async () => {
    open();
    const { user, dialog } = await startRequest(
      "orders",
      "Request for another application",
    );
    const dialogs = screen.getByRole("dialog");
    const order = [
      dialog.getByLabelText("Application name"),
      dialog.getByLabelText(/Reason/),
      dialog.getByRole("button", { name: "Cancel" }),
      dialog.getByRole("button", { name: "Send request" }),
    ];
    expect(order[0]).toHaveFocus();
    for (const next of order.slice(1)) {
      await user.tab();
      expect(next).toHaveFocus();
    }
    await user.tab();
    expect(dialogs).toContainElement(document.activeElement as HTMLElement);
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    expect(
      (await rowOf("orders")).getByRole("button", {
        name: "Request for another application on orders",
      }),
    ).toHaveFocus();
  });

  const problem = (status: number, code: string, title: string) =>
    http.post("/api/v1/requests", () =>
      HttpResponse.json(
        { status, code, title },
        { status, headers: { "Content-Type": "application/problem+json" } },
      ),
    );

  it("says that the name is in use, on the name, and focuses it", async () => {
    open();
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    // The name of a Consumer of another person.
    await user.type(
      dialog.getByLabelText("Application name"),
      "billing-portal",
    );
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    const field = dialog.getByLabelText("Application name");
    await waitFor(() =>
      expect(field).toHaveAccessibleDescription(/already in use/),
    );
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveFocus();
    // Typing again clears it.
    await user.type(field, "-2");
    await waitFor(() => expect(field).not.toHaveAttribute("aria-invalid"));
  });

  it("says that the name is in use because of a pending request of another person", async () => {
    open();
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    // Sara has `stock-sync` pending.
    await user.type(dialog.getByLabelText("Application name"), "stock-sync");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(
      await dialog.findByText(/already in use by someone else/),
    ).toBeVisible();
  });

  it("says that the request already exists", async () => {
    open();
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "partner-sync");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    const alert = await dialog.findByRole("alert");
    expect(alert).toHaveTextContent(/already has a request for this API/);
    expect(alert).toHaveTextContent(/Use another application name/);
  });

  it("says that the limit of pending requests is reached", async () => {
    open("/apis", "developer", (state) => {
      state.maxPending = 1;
    });
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "fresh-one");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /limit of requests waiting for a decision/,
    );
    // The window stays open, and nothing was sent.
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "Request sent" })).toBeNull();
  });

  it("says that the API takes no request any more, and reads the list again", async () => {
    const { state } = open();
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    // It starts to be retired while the window is open.
    state.apis.find(({ name }) => name === "inventory")!.status = "deleting";
    await user.type(dialog.getByLabelText("Application name"), "fresh-one");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /no longer takes requests/,
    );
    // The button under the window gained its reason, whose tooltip, still
    // marked as hovered, takes the first Escape.
    await user.keyboard("{Escape}{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    const button = (await rowOf("inventory")).getByRole("button", {
      name: "Request for another application on inventory",
    });
    await waitFor(() =>
      expect(button).toHaveAttribute("aria-disabled", "true"),
    );
  });

  it("says that the API is gone", async () => {
    open();
    server.use(problem(404, "notFound", "There is no such resource."));
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "fresh-one");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /no longer in your catalog/,
    );
  });

  it("says that the answer did not come, and that the request may exist", async () => {
    const state = createState("developer");
    server.use(
      http.post("/api/v1/requests", () => HttpResponse.error()),
      ...createHandlers(state),
    );
    const router = createMemoryRouter(routes, { initialEntries: ["/apis"] });
    render(<App router={router} />);
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "fresh-one");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /may have been sent/,
    );
  });

  it("shows the problem of the server when it has a field", async () => {
    open();
    server.use(
      http.post("/api/v1/requests", () =>
        HttpResponse.json(
          {
            status: 422,
            code: "validationFailed",
            title: "Not valid.",
            errors: [
              { field: "reason", message: "Use at most 500 characters." },
            ],
          },
          {
            status: 422,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const { user, dialog } = await startRequest(
      "inventory",
      "Request for another application",
    );
    await user.type(dialog.getByLabelText("Application name"), "fresh-one");
    await user.click(dialog.getByRole("button", { name: "Send request" }));
    await waitFor(() =>
      expect(dialog.getByLabelText(/Reason/)).toHaveAccessibleDescription(
        /at most 500/,
      ),
    );
  });
});
