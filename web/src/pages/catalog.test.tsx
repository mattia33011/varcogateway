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

const list = () => screen.findByRole("list", { name: "You can call" });
const pane = () => screen.getByRole("region", { name: "List of APIs" });
const names = (group: string) =>
  within(screen.getByRole("list", { name: group }))
    .getAllByRole("link")
    .map((link) => link.getAttribute("href")?.slice("/apis/".length));
/** The row of an API in the list, which is one link. */
const rowOf = async (name: string) => {
  await within(
    await screen.findByRole("region", { name: "List of APIs" }),
  ).findAllByRole("listitem");
  const link = pane().querySelector(`a[href="/apis/${name}"]`);
  if (!(link instanceof HTMLElement)) {
    throw new Error(`There is no row for ${name}.`);
  }
  return link;
};
/** Opens an API from the list, and gives what stands next to it. */
async function show(name: string) {
  await userEvent.click(await rowOf(name));
  await screen.findByRole("heading", { level: 1, name });
  return within(pane().nextElementSibling as HTMLElement);
}

async function startRequest(api: string) {
  const user = userEvent.setup();
  await show(api);
  const form = await screen.findByRole("form", {
    name: `Ask for access to ${api}`,
  });
  return { user, form: within(form) };
}

describe("navigation by level", () => {
  it("gives a Developer the APIs and My applications, and no Operator list", async () => {
    open();
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getAllByRole("link")).toHaveLength(2);
    expect(within(nav).getByRole("link", { name: "APIs" })).toBeInTheDocument();
    expect(
      within(nav).getByRole("link", { name: "My apps" }),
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
        .map((link) => link.textContent?.replace(/\d+ waiting$/, "")),
    ).toEqual(["APIs", "Requests", "Consumers", "History"]);
    expect(
      await screen.findByRole("heading", { level: 1, name: "APIs" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("You can call")).not.toBeInTheDocument();
  });

  it.each(["/consumers", "/history", "/consumers/mobile-app"])(
    "sends a Developer from %s back to the catalog",
    async (path) => {
      const { router } = open(path);
      await list();
      expect(router.state.location.pathname).toBe("/apis");
    },
  );

  it("opens an API of the catalog at its address, not the one of an Operator", async () => {
    open("/apis/inventory");
    await screen.findByRole("heading", { level: 1, name: "inventory" });
    expect(screen.queryByRole("button", { name: /Deploy/ })).toBeNull();
    expect(screen.queryByRole("link", { name: "Edit" })).toBeNull();
  });

  it("does not ask a Developer for the Operator lists", async () => {
    const asked: string[] = [];
    server.events.on("request:start", ({ request }) => {
      asked.push(new URL(request.url).pathname);
    });
    open();
    await list();
    server.events.removeAllListeners();
    expect(asked).not.toContain("/api/v1/apis");
    expect(asked).not.toContain("/api/v1/consumers");
  });
});

describe("the catalog", () => {
  it("says what the person can call, waits for and can ask for", async () => {
    open();
    await list();
    expect(names("You can call")).toEqual([
      "orders",
      "catalog",
      "legacy",
      "inventory",
    ]);
    expect(names("You can ask for")).toEqual([
      "payments",
      "shipping",
      "notifications",
    ]);
    expect(await rowOf("orders")).toHaveTextContent(/Granted$/);
    expect(await rowOf("catalog")).toHaveTextContent(
      /^catalog No Key needed Public$/,
    );
    expect(await rowOf("shipping")).toHaveTextContent(/Rejected$/);
    expect(
      screen.getByRole("heading", { name: "You can call 4 of 7 APIs." }),
    ).toBeInTheDocument();
    // What the person does not see is not listed.
    expect(pane().querySelector('a[href="/apis/weather"]')).toBeNull();
  });

  it("shows the address, the rate limit and how to call an API", async () => {
    open();
    const orders = await show("orders");
    expect(orders.getByText("Address").parentElement).toHaveTextContent(
      "https://api.example.com/orders",
    );
    expect(
      orders.getByText(/^\d+ requests per (second|minute)$/),
    ).toBeInTheDocument();
    expect(orders.getByLabelText("Shell")).toHaveTextContent(
      'curl "https://api.example.com/orders" \\ -H "Authorization: Bearer $VARCO_KEY"',
    );
  });

  it("does not show how to call what the person cannot call yet", async () => {
    open();
    const payments = await show("payments");
    expect(payments.queryByLabelText("Shell")).not.toBeInTheDocument();
    expect(
      payments.getByRole("heading", { name: "Ask for access" }),
    ).toBeInTheDocument();
    expect(
      payments.queryByRole("heading", { name: "Your applications" }),
    ).not.toBeInTheDocument();
  });

  it("shows the state of each application, with the reason and date", async () => {
    open();
    const inventory = await show("inventory");
    const states = inventory.getByRole("list", {
      name: "Your applications on inventory",
    });
    expect(within(states).getAllByRole("listitem")).toHaveLength(2);
    expect(within(states).getAllByText(/^Granted/)).toHaveLength(2);
    expect(
      within(states).getByRole("link", { name: "checkout-web" }),
    ).toHaveAttribute("href", "/applications/checkout-web");

    const orders = await show("orders");
    const pending = within(
      orders.getByRole("list", { name: "Your applications on orders" }),
    )
      .getByRole("link", { name: "checkout-web" })
      .closest("li");
    expect(pending).toHaveTextContent(/Pending/);

    const shipping = await show("shipping");
    expect(shipping.getByText(/^Rejected on/)).toHaveTextContent(
      /^Rejected on \w{3} \d+, \d{4}$/,
    );
    expect(shipping.getByText(/Shipping is internal for now/)).toBeVisible();
    expect(
      shipping.getByRole("heading", { name: "Ask again" }),
    ).toBeInTheDocument();
  });

  it("offers another application where one already exists", async () => {
    open();
    expect(
      (await show("inventory")).getByRole("heading", {
        name: "Ask for another application",
      }),
    ).toBeInTheDocument();
  });

  it("says that a Public API needs no Key, and does not offer to ask", async () => {
    open("/apis", "developer", (state) => {
      state.visibleApis = [...(state.visibleApis ?? []), "weather"];
      const weather = state.apis.find(({ name }) => name === "weather")!;
      weather.deployedSpec = {
        ...(weather.deployedSpec ?? weather.draft),
        protection: "public",
      };
      weather.deployed = true;
    });
    const weather = await show("weather");
    expect(weather.getByText(/it answers without a Key/)).toBeInTheDocument();
    expect(weather.queryByRole("form")).not.toBeInTheDocument();
    expect(weather.getByLabelText("Shell")).not.toHaveTextContent(
      "Authorization",
    );
  });

  it("says why an API being retired takes no request, instead of the form", async () => {
    open("/apis", "developer", (state) => {
      const legacy = state.apis.find(({ name }) => name === "legacy")!;
      legacy.deployedSpec = {
        ...(legacy.deployedSpec ?? legacy.draft),
        protection: "protected",
      };
    });
    const legacy = await show("legacy");
    expect(legacy.getByText(/being retired/)).toBeVisible();
    expect(legacy.queryByRole("form")).not.toBeInTheDocument();
  });

  it("searches names, applications and states, and keeps it in the address", async () => {
    const { router } = open();
    const user = userEvent.setup();
    await list();
    const search = screen.getByRole("searchbox", { name: "Find an API" });
    await user.type(search, "rejected");
    expect(names("You can ask for")).toEqual(["shipping"]);
    expect(screen.queryByRole("list", { name: "You can call" })).toBeNull();
    expect(router.state.location.search).toBe("?q=rejected");
    await user.clear(search);
    await user.type(search, "mobile-app");
    expect(names("You can call")).toEqual(["orders"]);
    await user.clear(search);
    await user.type(search, "nothing-like-this");
    await screen.findByText("No API matches “nothing-like-this”.");
    await user.click(screen.getByRole("button", { name: "Clear the search" }));
    await list();
    expect(router.state.location.search).toBe("");
  });

  it("says so for an API the person does not see", async () => {
    open("/apis/weather");
    expect(
      await screen.findByRole("heading", {
        name: "This API is not among those you can see",
      }),
    ).toBeInTheDocument();
  });

  it("shows the empty state", async () => {
    open("/apis", "developer", (state) => {
      state.visibleApis = ["no-such-api"];
    });
    expect(
      await screen.findByRole("heading", { name: "No APIs to show yet." }),
    ).toBeInTheDocument();
  });

  it("shows the loading state, then the list", async () => {
    open();
    expect(await screen.findByText("Loading APIs…")).toBeInTheDocument();
    await list();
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
    await screen.findByText("The APIs could not be read.");
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByRole("heading", { name: "No APIs to show yet." });
  });
});

describe("the request", () => {
  it("sends it, empties the form for the next one and says so", async () => {
    const { state } = open();
    const { user, form } = await startRequest("orders");
    // The name is checked as it is typed.
    await user.type(form.getByLabelText("Application name"), "Bad_Name");
    expect(await form.findByRole("alert")).toHaveTextContent(/lowercase/i);
    await user.clear(form.getByLabelText("Application name"));
    await user.type(form.getByLabelText("Application name"), "stock-board");
    await waitFor(() =>
      expect(form.queryByRole("alert")).not.toBeInTheDocument(),
    );
    await user.type(form.getByLabelText(/Reason/), "Wall display.");
    await user.click(form.getByRole("button", { name: "Send request" }));

    const notice = await screen.findByRole("status", { name: "Request sent" });
    expect(notice).toHaveTextContent("stock-board");
    expect(form.getByLabelText("Application name")).toHaveValue("");
    expect(form.getByLabelText(/Reason/)).toHaveValue("");
    expect(form.getByRole("button", { name: "Send request" })).toHaveFocus();
    expect(
      state.requests.find(({ application }) => application === "stock-board"),
    ).toMatchObject({ apiName: "orders", reason: "Wall display." });
    // Read again: the new application is pending on the page.
    const mine = within(
      screen.getByRole("list", { name: "Your applications on orders" }),
    );
    expect(
      (await mine.findByRole("link", { name: "stock-board" })).closest("li"),
    ).toHaveTextContent(/Pending/);
  });

  it("checks the length of the name and of the reason", async () => {
    open();
    const { user, form } = await startRequest("orders");
    await user.type(form.getByLabelText("Application name"), "a".repeat(64));
    expect(await form.findByRole("alert")).toHaveTextContent(
      "Use at most 63 characters.",
    );
    await user.clear(form.getByLabelText("Application name"));
    await user.type(form.getByLabelText("Application name"), "fine");
    await user.click(form.getByLabelText(/Reason/));
    await user.paste("x".repeat(501));
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
      "Use at most 500 characters.",
    );
    expect(screen.getByRole("form")).toBeInTheDocument();
  });

  it("asks for a name before sending", async () => {
    open();
    const { user, form } = await startRequest("orders");
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(await form.findByRole("alert")).toHaveTextContent("Enter a name.");
    expect(form.getByLabelText("Application name")).toHaveFocus();
  });

  it("is reached in order with the keyboard, and sent with Enter", async () => {
    const { state } = open();
    const { user, form } = await startRequest("orders");
    const name = form.getByLabelText("Application name");
    name.focus();
    for (const next of [
      form.getByLabelText(/Reason/),
      form.getByRole("button", { name: "Send request" }),
    ]) {
      await user.tab();
      expect(next).toHaveFocus();
    }
    await user.type(name, "stock-board{Enter}");
    await screen.findByRole("status", { name: "Request sent" });
    expect(
      state.requests.some(({ application }) => application === "stock-board"),
    ).toBe(true);
  });

  it("starts empty on another API", async () => {
    open();
    const { user, form } = await startRequest("orders");
    await user.type(form.getByLabelText("Application name"), "stock-board");
    const next = await startRequest("inventory");
    expect(next.form.getByLabelText("Application name")).toHaveValue("");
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
    const { user, form } = await startRequest("inventory");
    // The name of a Consumer of another person.
    await user.type(form.getByLabelText("Application name"), "billing-portal");
    await user.click(form.getByRole("button", { name: "Send request" }));
    const field = form.getByLabelText("Application name");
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
    const { user, form } = await startRequest("inventory");
    // Sara has `stock-sync` pending.
    await user.type(form.getByLabelText("Application name"), "stock-sync");
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(
      await form.findByText(/already in use by someone else/),
    ).toBeVisible();
  });

  it("says that the request already exists", async () => {
    open();
    const { user, form } = await startRequest("inventory");
    await user.type(form.getByLabelText("Application name"), "partner-sync");
    await user.click(form.getByRole("button", { name: "Send request" }));
    const alert = await form.findByRole("alert");
    expect(alert).toHaveTextContent(/already has a request for this API/);
    expect(alert).toHaveTextContent(/Use another application name/);
  });

  it("says that the limit of pending requests is reached", async () => {
    open("/apis", "developer", (state) => {
      state.maxPending = 1;
    });
    const { user, form } = await startRequest("inventory");
    await user.type(form.getByLabelText("Application name"), "fresh-one");
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
      /limit of requests waiting for a decision/,
    );
    // What was typed stays, and nothing was sent.
    expect(screen.getByRole("form")).toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "Request sent" })).toBeNull();
  });

  it("says that the API takes no request any more, and reads the list again", async () => {
    const { state } = open();
    const { user, form } = await startRequest("inventory");
    // It starts to be retired while the person writes.
    state.apis.find(({ name }) => name === "inventory")!.status = "deleting";
    await user.type(form.getByLabelText("Application name"), "fresh-one");
    await user.click(form.getByRole("button", { name: "Send request" }));
    // The catalog is read again: the form, that says it first, makes way for the page.
    await waitFor(() =>
      expect(screen.queryByRole("form")).not.toBeInTheDocument(),
    );
    expect(screen.getByText(/being retired/)).toBeInTheDocument();
  });

  it("says that the API is gone", async () => {
    open();
    server.use(problem(404, "notFound", "There is no such resource."));
    const { user, form } = await startRequest("inventory");
    await user.type(form.getByLabelText("Application name"), "fresh-one");
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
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
    const { user, form } = await startRequest("inventory");
    await user.type(form.getByLabelText("Application name"), "fresh-one");
    await user.click(form.getByRole("button", { name: "Send request" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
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
    const { user, form } = await startRequest("inventory");
    await user.type(form.getByLabelText("Application name"), "fresh-one");
    await user.click(form.getByRole("button", { name: "Send request" }));
    await waitFor(() =>
      expect(form.getByLabelText(/Reason/)).toHaveAccessibleDescription(
        /at most 500/,
      ),
    );
  });
});
