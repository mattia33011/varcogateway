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

const table = () =>
  screen.findByRole("table", { name: /^Requests for access/ });
const rowOf = async (application: string) => {
  const row = within(await table())
    .getByText(application, { selector: "td span" })
    .closest("tr");
  return within(row!);
};

const problem = (status: number, code: string, title: string) =>
  HttpResponse.json(
    { status, code, title },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );

async function start(application: string, verb: "Approve" | "Reject") {
  const user = userEvent.setup();
  const row = await rowOf(application);
  await user.click(
    row.getByRole("button", { name: new RegExp(`^${verb} ${application} on`) }),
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
  it("opens on the pending requests, with the person as the server gives it", async () => {
    open();
    const rows = within(await table())
      .getAllByRole("row")
      .slice(1);
    expect(rows).toHaveLength(5);
    const stock = await rowOf("stock-sync");
    expect(stock.getByText("oidc:sara@example.com")).toBeInTheDocument();
    expect(stock.getByText("inventory")).toBeInTheDocument();
    expect(stock.getByText("40 min")).toBeInTheDocument();
    expect(stock.getByText("Pending")).toBeInTheDocument();
    expect(stock.getByText("No reason given")).toBeInTheDocument();
    const orders = await rowOf("ops-dashboard");
    expect(orders.getByText(/Read-only dashboard/)).toBeInTheDocument();
  });

  it("counts the requests in each state, pending first", async () => {
    open();
    await table();
    const pills = within(screen.getByRole("group", { name: "Filter" }));
    expect(
      pills.getAllByRole("button").map((pill) => pill.textContent),
    ).toEqual([
      "Pending 5",
      "Approved 5",
      "Rejected 2",
      "Withdrawn 1",
      "All 13",
    ]);
    expect(pills.getByRole("button", { name: /^Pending/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  it("says how many requests are for APIs the person cannot decide", async () => {
    open();
    await table();
    expect(
      screen.getByText(/^2 requests are for APIs you cannot decide\./),
    ).toBeInTheDocument();
    // Nothing about them: not its API, not its person.
    expect(screen.queryByText("alerts-bot")).not.toBeInTheDocument();
    expect(screen.queryByText("notifications")).not.toBeInTheDocument();
  });

  it("has no note when every request can be decided", async () => {
    open("/requests", "approver", (state) => {
      delete state.decidableApis;
    });
    await table();
    expect(screen.queryByText(/you cannot decide/)).not.toBeInTheDocument();
  });

  it("shows the previous outcome of the same person, API and application", async () => {
    open();
    const printer = await rowOf("label-printer");
    expect(printer.getByText("Asked before:")).toBeInTheDocument();
    expect(
      printer.getByText(/Use the warehouse application instead/),
    ).toBeInTheDocument();
    expect(
      (await rowOf("stock-sync")).queryByText("Asked before:"),
    ).not.toBeInTheDocument();
  });

  it("shows decided requests with who decided and why, and never a Key", async () => {
    const { router } = open("/requests?filter=rejected");
    const closed = await rowOf("partner-sync");
    expect(closed.getAllByText(/oidc:omar@example.com/).length).toBeGreaterThan(
      0,
    );
    expect(
      closed.getByText(/Shipping is internal for now/),
    ).toBeInTheDocument();
    expect(closed.queryByRole("button")).not.toBeInTheDocument();
    expect(router.state.location.search).toBe("?filter=rejected");
    expect(document.body.textContent).not.toMatch(/vk_/);
  });

  it("shows the reason the controller closed a request with, and the remedy", async () => {
    open("/requests?filter=rejected", "approver", (state) => {
      const closed = state.requests.find(
        ({ application, state }) =>
          application === "partner-sync" && state === "rejected",
      )!;
      closed.statusReason = {
        code: "apiUnavailable",
        message: "The API was withdrawn: the request was closed.",
      };
    });
    const closed = await rowOf("partner-sync");
    expect(closed.getByText(/The API was withdrawn/)).toBeInTheDocument();
    expect(closed.getByText(/Nothing to do: the API was/)).toBeInTheDocument();
  });

  it("filters by state and by search, and says when nothing matches", async () => {
    open();
    const user = userEvent.setup();
    await table();
    await user.click(screen.getByRole("button", { name: /^Approved/ }));
    expect(await rowOf("billing-portal")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /^All/ }));
    await user.type(screen.getByRole("searchbox"), "tom@");
    expect(within(await table()).getAllByRole("row")).toHaveLength(3);
    await user.clear(screen.getByRole("searchbox"));
    await user.type(screen.getByRole("searchbox"), "nothing like this");
    await screen.findByRole("heading", { name: "No requests match" });
    await user.click(
      screen.getByRole("button", { name: "Clear search and filter" }),
    );
    expect(
      (await rowOf("stock-sync")).getByText("Pending"),
    ).toBeInTheDocument();
  });

  it("says when there is no pending request, and offers all of them", async () => {
    open("/requests", "approver", (state) => {
      state.requests = state.requests.filter(
        ({ state }) => state !== "pending",
      );
    });
    await screen.findByRole("heading", { name: "No pending requests" });
    await userEvent.click(
      screen.getByRole("button", { name: "Show all requests" }),
    );
    await table();
  });

  it("says when there are no requests at all", async () => {
    open("/requests", "approver", (state) => {
      state.requests = [];
    });
    await screen.findByRole("heading", { name: "No requests yet" });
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
    await screen.findByRole("heading", {
      name: "The requests could not be read",
    });
    answer = true;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await screen.findByRole(
      "table",
      { name: /^Requests for access/ },
      { timeout: 5000 },
    );
  });

  it("keeps the buttons in the row, with no scroll to reach them", async () => {
    open();
    const row = await rowOf("stock-sync");
    const approve = row.getByRole("button", { name: /^Approve stock-sync/ });
    expect(approve.closest(".overflow-x-auto")).toBeNull();
    expect(
      row.getByRole("button", { name: /^Reject stock-sync/ }),
    ).toBeVisible();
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
    const row = await rowOf("stock-sync");
    expect(row.getByText("Applying approval…")).toBeInTheDocument();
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
    expect(
      screen.getByRole("button", { name: /^Pending 4/ }),
    ).toBeInTheDocument();
  }, 15_000);

  it("rejects without a reason", async () => {
    const { state } = open();
    const { user, dialog } = await start("ops-dashboard", "Reject");
    await user.click(dialog.getByRole("button", { name: "Reject" }));
    const row = await rowOf("ops-dashboard");
    expect(await row.findByText("Applying rejection…")).toBeInTheDocument();
    expect(
      state.requests.find(({ application }) => application === "ops-dashboard")
        ?.state,
    ).toBe("pending");
  });

  it("can be cancelled with the keyboard, and gives the focus back", async () => {
    open();
    const row = await rowOf("stock-sync");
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
      await (await rowOf("stock-sync")).findByText("Applying rejection…"),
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
    const row = await rowOf("ops-dashboard");
    expect(row.getByText("The application name is taken.")).toBeInTheDocument();
    expect(row.getByText(/The request has to be rejected/)).toBeInTheDocument();
    // Rejecting stays possible.
    expect(
      row.getByRole("button", { name: /^Reject ops-dashboard/ }),
    ).not.toHaveAttribute("aria-disabled");
  });
});
