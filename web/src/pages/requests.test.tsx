// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

afterEach(() => vi.useRealTimers());

function open(
  path = "/requests",
  scenario: MockScenario = "approver",
  change: (state: ReturnType<typeof createState>) => void = () => {},
  settleAfter = 60_000,
) {
  const state = createState(scenario);
  change(state);
  server.use(...createHandlers(state, { settleAfter }));
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return { state, router };
}

const pane = () => screen.findByRole("region", { name: "List of requests" });
/** The applications of a group of the list, in order. */
const group = async (name: string) =>
  within(await within(await pane()).findByRole("list", { name }))
    .getAllByRole("link")
    .map((link) => link.querySelector("strong")?.textContent);
const waiting = () => group("Waiting for you, oldest first");
/** The row of a request in the list, which is one link. */
const rowOf = async (application: string, api: string) => {
  const rows = await within(await pane()).findAllByRole("link");
  const row = rows.find((link) =>
    new RegExp(`^${application} .*, for ${api} `).test(link.textContent ?? ""),
  );
  if (!row) {
    throw new Error(`There is no row for ${application} on ${api}.`);
  }
  return row;
};
/** What stands next to the list. */
const detail = async () =>
  within((await pane()).nextElementSibling as HTMLElement);
const question = (application: string, api: string) =>
  screen.findByRole("heading", { name: `Let ${application} call ${api}?` });
/** Opens a request from the list. */
async function show(application: string, api: string) {
  await userEvent.click(await rowOf(application, api));
  await screen.findByRole("heading", {
    level: 1,
    name: new RegExp(`${application}.* call ${api}`),
  });
  return detail();
}

const problem = (status: number, code: string, title: string) =>
  HttpResponse.json(
    { status, code, title },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );

const apiOf: Record<string, string> = {
  "stock-sync": "inventory",
  "ops-dashboard": "orders",
};

async function start(application: string, verb: "Approve" | "Reject") {
  const user = userEvent.setup();
  const view = await show(application, apiOf[application]!);
  await user.click(
    view.getByRole("button", {
      name: new RegExp(`^${verb} ${application} on`),
    }),
  );
  const dialog = await screen.findByRole("dialog", {
    name: new RegExp(`^${verb} ${application} on`),
  });
  return { user, dialog: within(dialog) };
}

describe("navigation by action", () => {
  it("shows Requests with the number of pending ones to who can decide", async () => {
    open("/apis");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const link = await within(nav).findByRole("link", { name: /^Requests/ });
    expect(link).toHaveAttribute("href", "/requests");
    await waitFor(() =>
      expect(link.closest("li")).toHaveTextContent("Requests5"),
    );
  });

  it("has no Requests for an Operator who cannot decide", async () => {
    open("/apis", "read-only");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    await within(nav).findByRole("link", { name: "History" });
    expect(
      within(nav).queryByRole("link", { name: /^Requests/ }),
    ).not.toBeInTheDocument();
  });

  it("has no Requests for a Developer, who has My applications elsewhere", async () => {
    open("/apis", "developer");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    await within(nav).findByRole("link", { name: "APIs" });
    expect(
      within(nav).queryByRole("link", { name: /^Requests/ }),
    ).not.toBeInTheDocument();
  });

  it.each(["read-only", "developer"] as const)(
    "sends the %s scenario away from the address",
    async (scenario) => {
      const { router } = open("/requests", scenario);
      await waitFor(() => expect(router.state.location.pathname).toBe("/apis"));
      await screen.findByRole("heading", { level: 1, name: "APIs" });
    },
  );
});

describe("the list", () => {
  it("opens on the oldest request to decide, as a question", async () => {
    open();
    await question("billing-portal", "payments");
    expect(await waiting()).toEqual([
      "billing-portal",
      "label-printer",
      "ops-dashboard",
      "checkout-web",
      "stock-sync",
    ]);
    expect(await rowOf("billing-portal", "payments")).toHaveAttribute(
      "aria-current",
      "page",
    );
    const stock = await rowOf("stock-sync", "inventory");
    expect(stock).toHaveTextContent(
      /^stock-sync sara@example.com, for inventory 40 min$/,
    );
    expect(stock).not.toHaveAttribute("aria-current");
  });

  it("shows one request at a time, with the person as the server gives it", async () => {
    const { router } = open();
    let view = await show("stock-sync", "inventory");
    expect(router.state.location.pathname).toMatch(/^\/requests\/./);
    expect(view.getByText(/^oidc:sara@example.com asked/)).toHaveTextContent(
      "oidc:sara@example.com asked 40 min ago.",
    );
    expect(view.getByText("No reason given")).toBeInTheDocument();
    expect(
      await view.findByRole("link", { name: /have access$|has access$/ }),
    ).toHaveAttribute("href", "/apis/inventory");

    view = await show("ops-dashboard", "orders");
    expect(view.getByText(/Read-only dashboard/)).toBeInTheDocument();
  });

  it("keeps the question while the list changes under it", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { state } = open();
    await question("billing-portal", "payments");
    // Someone else answers it, and the list is read again.
    state.requests.find(
      ({ application, state }) =>
        application === "billing-portal" && state === "pending",
    )!.state = "rejected";
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(
      await screen.findByRole("heading", {
        name: "billing-portal asked to call payments",
      }),
    ).toBeInTheDocument();
    expect(await waiting()).toHaveLength(4);
  });

  it("says how many requests are for APIs the person cannot decide", async () => {
    open();
    await waiting();
    expect(
      screen.getByText(/^2 requests are for APIs you cannot decide\./),
    ).toBeInTheDocument();
    // Nothing about them: not its API, not its person.
    await userEvent.click(
      screen.getByRole("button", { name: "Show 8 answered" }),
    );
    expect(document.body).not.toHaveTextContent("alerts-bot");
    expect(document.body).not.toHaveTextContent("notifications");
  });

  it("has no note when every request can be decided", async () => {
    open("/requests", "approver", (state) => {
      delete state.decidableApis;
    });
    await waiting();
    expect(screen.queryByText(/you cannot decide/)).not.toBeInTheDocument();
  });

  it("shows the previous outcome of the same person, API and application", async () => {
    open();
    let view = await show("label-printer", "shipping");
    expect(view.getByText("Asked before:")).toBeInTheDocument();
    expect(
      view.getByText(/Use the warehouse application instead/),
    ).toBeInTheDocument();
    view = await show("stock-sync", "inventory");
    expect(view.queryByText("Asked before:")).not.toBeInTheDocument();
  });

  it("shows the answered requests on demand, with who decided and why, and never a Key", async () => {
    open();
    await waiting();
    expect(screen.queryByRole("list", { name: "Answered" })).toBeNull();
    await userEvent.click(
      screen.getByRole("button", { name: "Show 8 answered" }),
    );
    expect(await group("Answered")).toHaveLength(8);
    expect(await rowOf("partner-sync", "shipping")).toHaveTextContent(
      /Rejected$/,
    );
    const view = await show("partner-sync", "shipping");
    expect(view.getByText(/Rejected by oidc:omar@example.com/)).toBeVisible();
    expect(view.getByText(/Shipping is internal for now/)).toBeInTheDocument();
    expect(view.queryByRole("button")).not.toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/vk_/);
  });

  it("shows the reason the controller closed a request with, and the remedy", async () => {
    const { state, router } = open("/requests", "approver", (state) => {
      const closed = state.requests.find(
        ({ application, apiName, state }) =>
          application === "partner-sync" &&
          apiName === "shipping" &&
          state === "rejected",
      )!;
      closed.statusReason = {
        code: "apiUnavailable",
        message: "The API was withdrawn: the request was closed.",
      };
    });
    const { id } = state.requests.find(({ statusReason }) => statusReason)!;
    await act(() => router.navigate(`/requests/${id}`));
    expect(await screen.findByText(/The API was withdrawn/)).toBeVisible();
    expect(screen.getByText(/Nothing to do: the API was/)).toBeInTheDocument();
    // The one that is open is in sight in the list, though it is answered.
    expect(await rowOf("partner-sync", "shipping")).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  it("searches among all of them, and says when nothing matches", async () => {
    const { router } = open();
    const user = userEvent.setup();
    await waiting();
    const search = screen.getByRole("searchbox", {
      name: "Find by person, API or reason",
    });
    await user.type(search, "tom@");
    expect(await waiting()).toEqual(["label-printer"]);
    expect(await group("Answered")).toHaveLength(1);
    expect(router.state.location.search).toBe("?q=tom%40");
    await user.clear(search);
    // The word of the state is searched too.
    await user.type(search, "withdrawn");
    expect(await group("Answered")).toHaveLength(1);
    await user.clear(search);
    await user.type(search, "nothing like this");
    await screen.findByText("No request matches “nothing like this”.");
    await user.click(screen.getByRole("button", { name: "Clear the search" }));
    expect(await waiting()).toHaveLength(5);
    expect(router.state.location.search).toBe("");
  });

  it("says when nothing is waiting, and still offers the answered", async () => {
    open("/requests", "approver", (state) => {
      state.requests = state.requests.filter(
        ({ state }) => state !== "pending",
      );
    });
    await screen.findByRole("heading", { name: "Nothing is waiting for you." });
    expect(screen.getByText("No request is waiting for you.")).toBeVisible();
    await userEvent.click(
      screen.getByRole("button", { name: "Show 8 answered" }),
    );
    expect(await group("Answered")).toHaveLength(8);
  });

  it("says when there are no requests at all", async () => {
    open("/requests", "approver", (state) => {
      state.requests = [];
    });
    await screen.findByRole("heading", { name: "No requests yet." });
  });

  it("says when there is no request at the address", async () => {
    open("/requests/no-such-request");
    await screen.findByRole("heading", {
      name: "There is no request at this address",
    });
    expect(await waiting()).toHaveLength(5);
  });

  it("fails with a way to try again", async () => {
    let answer = false;
    const { state } = open();
    server.use(
      http.get("/api/v1/requests", () =>
        answer
          ? HttpResponse.json({ items: state.requests, undecidable: 0 })
          : problem(503, "clusterUnavailable", "No cluster."),
      ),
    );
    await screen.findByText("The requests could not be read.");
    answer = true;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByRole(
      "list",
      { name: "Waiting for you, oldest first" },
      { timeout: 5000 },
    );
  });
});

describe("a decision", () => {
  it("approves with a reason, shows it applying, and the request leaves pending", async () => {
    const { state } = open("/requests", "approver", () => {}, 100);
    const { user, dialog } = await start("stock-sync", "Approve");
    expect(dialog.getByText(/oidc:sara@example.com/)).toBeInTheDocument();
    await user.type(dialog.getByRole("textbox", { name: /Reason/ }), "Fine.");
    await user.click(dialog.getByRole("button", { name: "Approve" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    const row = await detail();
    expect(row.getByText("Applying approval…")).toBeInTheDocument();
    expect(await rowOf("stock-sync", "inventory")).toHaveTextContent(
      /Applying…$/,
    );
    // The next question is one step away.
    expect(row.getByRole("link", { name: /^Next: / })).toHaveTextContent(
      "Next: billing-portal for payments",
    );
    // Still there, unavailable and explained, and it keeps the focus.
    expect(
      row.getByRole("button", { name: /^Approve stock-sync/ }),
    ).toHaveAttribute("aria-disabled", "true");
    // The list is read again by itself until the controller is done.
    await waitFor(
      () =>
        expect(
          screen.queryByText("Applying approval…"),
        ).not.toBeInTheDocument(),
      { timeout: 8000 },
    );
    expect(
      state.requests.find(({ application }) => application === "stock-sync"),
    ).toMatchObject({ state: "approved", decisionReason: "Fine." });
    expect(await waiting()).toHaveLength(4);
    expect(
      screen.getByRole("heading", {
        name: "stock-sync asked to call inventory",
      }),
    ).toBeInTheDocument();
  }, 15_000);

  it("rejects without a reason", async () => {
    const { state } = open();
    const { user, dialog } = await start("ops-dashboard", "Reject");
    await user.click(dialog.getByRole("button", { name: "Reject" }));
    const row = await detail();
    expect(await row.findByText("Applying rejection…")).toBeInTheDocument();
    expect(
      state.requests.find(({ application }) => application === "ops-dashboard")
        ?.state,
    ).toBe("pending");
  });

  it("can be cancelled with the keyboard, and gives the focus back", async () => {
    open();
    const row = await show("stock-sync", "inventory");
    const approve = row.getByRole("button", { name: /^Approve stock-sync/ });
    const user = userEvent.setup();
    approve.focus();
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("textbox", { name: /Reason/ }),
    ).toHaveFocus();
    await user.keyboard("{Escape}");
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    expect(approve).toHaveFocus();
  });

  it("refuses a reason that is too long", async () => {
    open();
    const { user, dialog } = await start("stock-sync", "Approve");
    await user.click(dialog.getByRole("textbox", { name: /Reason/ }));
    await user.paste("x".repeat(501));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      "Use at most 500 characters.",
    );
    await user.click(dialog.getByRole("button", { name: "Approve" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("says that the request was already decided", async () => {
    open();
    const { user, dialog } = await start("stock-sync", "Approve");
    server.use(
      http.post("/api/v1/requests/:id/approve", () =>
        problem(
          409,
          "alreadyDecided",
          "This request has already been decided.",
        ),
      ),
    );
    await user.click(dialog.getByRole("button", { name: "Approve" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /already been decided/,
    );
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("says that the name is in use, with what to do", async () => {
    open("/requests", "approver", (state) => {
      state.consumers.push({
        name: "stock-sync",
        deleting: false,
        keys: [],
        apis: [],
        owner: "oidc:someone-else@example.com",
      });
    });
    const { user, dialog } = await start("stock-sync", "Approve");
    await user.click(dialog.getByRole("button", { name: "Approve" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /already used by another person or by an Operator. The request has to be rejected/,
    );
    // Rejecting is still possible.
    await user.click(dialog.getByRole("button", { name: "Cancel" }));
    const again = await start("stock-sync", "Reject");
    await again.user.click(
      again.dialog.getByRole("button", { name: "Reject" }),
    );
    expect(
      await (await detail()).findByText("Applying rejection…"),
    ).toBeInTheDocument();
  });

  it.each([
    ["apiNotRequestable", 409, /no longer deployed/],
    ["forbidden", 403, /cannot decide requests for this API/],
    ["notFound", 404, /no longer exists/],
  ] as const)("says what %s means", async (code, status, text) => {
    open();
    const { user, dialog } = await start("stock-sync", "Reject");
    server.use(
      http.post("/api/v1/requests/:id/reject", () =>
        problem(status, code, "Refused."),
      ),
    );
    await user.click(dialog.getByRole("button", { name: "Reject" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(text);
  });

  it("says that the outcome is not known when there is no answer", async () => {
    open();
    const { user, dialog } = await start("stock-sync", "Approve");
    server.use(
      http.post("/api/v1/requests/:id/approve", () => HttpResponse.error()),
    );
    await user.click(dialog.getByRole("button", { name: "Approve" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      /may have been recorded/,
    );
  });

  it("shows what the controller could not apply, with the remedy", async () => {
    open("/requests", "approver", (state) => {
      const request = state.requests.find(
        ({ application }) => application === "ops-dashboard",
      )!;
      request.statusReason = {
        code: "nameInUse",
        message: "The application name is taken.",
      };
    });
    expect(await rowOf("ops-dashboard", "orders")).toHaveTextContent(
      /Not applied$/,
    );
    const row = await show("ops-dashboard", "orders");
    expect(row.getByText("The application name is taken.")).toBeInTheDocument();
    expect(row.getByText(/The request has to be rejected/)).toBeInTheDocument();
    // Rejecting stays possible.
    expect(
      row.getByRole("button", { name: /^Reject ops-dashboard/ }),
    ).not.toHaveAttribute("aria-disabled");
  });
});
