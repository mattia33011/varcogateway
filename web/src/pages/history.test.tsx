// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function mock() {
  const state = createState("editor");
  server.use(...createHandlers(state, { settleAfter: 60_000 }));
  return state;
}

function open(path = "/history") {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return { router, ...render(<App router={router} />) };
}

// The rows of the body of the table, without the heading row.
const entries = async () =>
  within(await screen.findByRole("table", { name: "History" }))
    .getAllByRole("row")
    .slice(1);

const problem = (status: number, code: string, title: string) =>
  HttpResponse.json(
    { status, code, title },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );

describe("the History page", () => {
  it("shows when, who, what, on which resource, and the outcome", async () => {
    mock();
    open();
    const rows = await entries();
    expect(rows).toHaveLength(5);
    const grant = rows[2]!;
    const view = within(grant);
    expect(view.getByText("oidc:operator@example.com")).toBeInTheDocument();
    expect(view.getByText("Granted an Access")).toBeInTheDocument();
    expect(view.getByText("access.grant")).toBeInTheDocument();
    expect(view.getByText("API")).toBeInTheDocument();
    expect(view.getByRole("link", { name: "orders" })).toHaveAttribute(
      "href",
      "/apis/orders",
    );
    expect(view.getByRole("link", { name: "back-office" })).toHaveAttribute(
      "href",
      "/consumers/back-office",
    );
    expect(view.getByText("Success")).toBeInTheDocument();
    // The exact moment is there, in the readable one.
    const time = grant.querySelector("time");
    expect(time).toHaveAttribute("title", "2026-11-28T10:10:00Z");
    expect(time).toHaveAttribute("datetime", "2026-11-28T10:10:00Z");
    // A session has no resource name, so no link.
    expect(within(rows[4]!).queryByRole("link")).not.toBeInTheDocument();
    expect(within(rows[4]!).getByText("Signed in")).toBeInTheDocument();
  });

  it("is read-only and says that kubectl and git changes are not recorded", async () => {
    mock();
    open();
    await entries();
    expect(screen.getByText(/Changes made with/).textContent).toMatch(
      /kubectl.* or git are not\./,
    );
    expect(
      screen.queryByRole("button", { name: /^(new|create|delete|save)/i }),
    ).not.toBeInTheDocument();
  });

  it("tells an entry never confirmed from a real failure", async () => {
    mock();
    open();
    const [unconfirmed, failed] = await entries();
    expect(
      within(unconfirmed!).getByText("Pending or not confirmed"),
    ).toBeInTheDocument();
    expect(
      within(unconfirmed!).getByText(/check the resources/i),
    ).toBeInTheDocument();
    expect(within(unconfirmed!).queryByText("Failure")).not.toBeInTheDocument();
    // The API is deleted for the entry: nothing to link to.
    expect(within(unconfirmed!).queryByRole("link")).not.toBeInTheDocument();
    expect(within(failed!).getByText("Failure")).toBeInTheDocument();
    expect(
      within(failed!).queryByText(/not confirmed/i),
    ).not.toBeInTheDocument();
  });

  it("shows only the fields of the contract", async () => {
    const state = mock();
    server.use(
      http.get("/api/v1/history", () =>
        HttpResponse.json({
          items: [
            {
              ...state.history[2],
              keyHash: "SECRETHASH",
              value: "vk_SECRETVALUE",
            },
          ],
        }),
      ),
    );
    open();
    await entries();
    expect(document.body.textContent).not.toMatch(/SECRET/);
    expect(document.body.innerHTML).not.toMatch(/SECRET/);
  });

  it("loads more with the cursor, and says when the end is reached", async () => {
    const state = mock();
    const base = state.history.length;
    for (let i = 0; i < 70; i++) {
      state.history.push({
        id: String(100 + i),
        time: "2026-11-27T10:00:00Z",
        actor: "oidc:operator@example.com",
        action: "api.deploy",
        resourceType: "api",
        resourceName: `old-${i}`,
        outcome: "success",
        confirmed: true,
      });
    }
    const user = userEvent.setup();
    open();
    expect(await entries()).toHaveLength(50);
    await user.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(async () => expect(await entries()).toHaveLength(base + 70));
    expect(
      screen.queryByRole("button", { name: "Load more" }),
    ).not.toBeInTheDocument();
    expect(screen.getByText(/whole history/)).toBeInTheDocument();
  });

  it("filters by type and name", async () => {
    mock();
    const user = userEvent.setup();
    open();
    await entries();
    await user.selectOptions(screen.getByLabelText("Resource type"), "session");
    await user.click(screen.getByRole("button", { name: "Filter" }));
    await waitFor(async () => expect(await entries()).toHaveLength(1));

    await user.selectOptions(screen.getByLabelText("Resource type"), "");
    await user.type(screen.getByLabelText("Resource name"), "orders{Enter}");
    await waitFor(async () => expect(await entries()).toHaveLength(2));

    await user.click(screen.getByRole("button", { name: "Clear" }));
    await waitFor(async () => expect(await entries()).toHaveLength(5));
  });

  it("refuses a name that cannot be one without asking", async () => {
    mock();
    let asked = 0;
    server.events.on("request:start", ({ request }) => {
      if (new URL(request.url).searchParams.has("resourceName")) {
        asked++;
      }
    });
    const user = userEvent.setup();
    open();
    await entries();
    const name = screen.getByLabelText("Resource name");
    await user.type(name, "Not Valid{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(/lowercase/);
    expect(name).toHaveAccessibleDescription(/lowercase/);
    expect(asked).toBe(0);
    // The list is still the one that was read.
    expect(await entries()).toHaveLength(5);
  });

  it("explains an empty filter", async () => {
    mock();
    const user = userEvent.setup();
    open();
    await entries();
    await user.type(screen.getByLabelText("Resource name"), "nothing{Enter}");
    expect(
      await screen.findByRole("heading", {
        name: "No entry matches this filter",
      }),
    ).toBeInTheDocument();
  });

  it("explains an empty history", async () => {
    mock().history.length = 0;
    open();
    expect(
      await screen.findByRole("heading", { name: "Nothing recorded yet" }),
    ).toBeInTheDocument();
  });

  it("shows the problem of the server for a filter, and recovers", async () => {
    mock();
    server.use(
      http.get("/api/v1/history", ({ request }) =>
        new URL(request.url).searchParams.get("resourceName") === "bad"
          ? problem(422, "validationFailed", "The request is not valid.")
          : undefined,
      ),
    );
    const user = userEvent.setup();
    open();
    await entries();
    await user.type(screen.getByLabelText("Resource name"), "bad{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The request is not valid.",
    );
    await user.click(screen.getByRole("button", { name: "Clear" }));
    expect(await entries()).toHaveLength(5);
  });

  it("says when it cannot be read, and tries again", async () => {
    mock();
    let broken = true;
    server.use(
      http.get("/api/v1/history", () =>
        broken
          ? problem(503, "unavailable", "The database is down.")
          : undefined,
      ),
    );
    const user = userEvent.setup();
    open();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The history could not be read",
    );
    broken = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await entries()).toHaveLength(5);
  });

  it("shows the usual state without permission", async () => {
    mock();
    server.use(
      http.get("/api/v1/history", () =>
        problem(403, "forbidden", "You do not have permission to do this."),
      ),
    );
    open();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "You do not have permission to read the history",
    );
    expect(
      screen.queryByRole("button", { name: "Try again" }),
    ).not.toBeInTheDocument();
  });

  it("keeps what it read and says it may be out of date when a read fails", async () => {
    mock();
    const user = userEvent.setup();
    open();
    await entries();
    server.use(
      http.get("/api/v1/history", () =>
        problem(503, "unavailable", "The database is down."),
      ),
    );
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(
      await screen.findByText(/It may be out of date/),
    ).toBeInTheDocument();
    expect(await entries()).toHaveLength(5);
  });
});
