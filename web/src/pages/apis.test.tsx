// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

function mock(scenario: MockScenario = "editor") {
  const state = createState(scenario);
  server.use(...createHandlers(state));
  return state;
}

function open(path = "/apis") {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return router;
}

const list = () => screen.findByRole("list", { name: "Running, and drafts" });
const pane = () => screen.getByRole("region", { name: "List of APIs" });
/** The row of an API in the list, which is one link. */
const row = async (name: string) => {
  await within(
    await screen.findByRole("region", { name: "List of APIs" }),
  ).findAllByRole("listitem");
  const link = pane().querySelector(`a[href="/apis/${name}"]`);
  if (!(link instanceof HTMLElement)) {
    throw new Error(`There is no row for ${name}.`);
  }
  return link;
};
const names = (group: string) =>
  within(screen.getByRole("list", { name: group }))
    .getAllByRole("link")
    .map((link) => link.getAttribute("href")?.slice("/apis/".length));
const shown = () =>
  [...pane().querySelectorAll("li a")].map((link) =>
    link.getAttribute("href")?.slice("/apis/".length),
  );
const search = () => screen.getByRole("searchbox", { name: "Find an API" });
/** What stands next to the list while no API is open. */
const needs = () => screen.findByRole("region", { name: "What needs you" });
const fact = (name: string) => within(screen.getByRole("group", { name }));
const refuse = (path: string) =>
  http.get(path, () =>
    HttpResponse.json(
      { status: 501, code: "internal", title: "Not implemented." },
      { status: 501, headers: { "Content-Type": "application/problem+json" } },
    ),
  );

const unavailable = http.get("/api/v1/apis", () =>
  HttpResponse.json(
    { status: 503, code: "clusterUnavailable", title: "No cluster." },
    { status: 503, headers: { "Content-Type": "application/problem+json" } },
  ),
);
/** Lets time pass, with the answers that come meanwhile. */
const pass = (milliseconds: number) =>
  act(() => vi.advanceTimersByTimeAsync(milliseconds));

describe("API list", () => {
  it("puts first what needs a person, then the rest", async () => {
    mock();
    open();
    await list();
    expect(names("Needs you")).toEqual(["payments", "weather", "orders-next"]);
    expect(names("Running, and drafts")).toEqual([
      "orders",
      "catalog",
      "legacy",
      "reports",
    ]);
  });

  it("shows every API with its address and the word of its state", async () => {
    mock();
    open();
    expect(await row("orders")).toHaveTextContent(/\/orders.*Ready$/);
    expect(await row("payments")).toHaveTextContent(
      /\/payments, changes to deploy.*Stopped$/,
    );
    expect(await row("weather")).toHaveTextContent(/\/weather.*Moving$/);
    expect(await row("catalog")).toHaveTextContent(
      /\/catalog, no Key needed.*Public$/,
    );
    expect(await row("legacy")).toHaveTextContent(/Deleting$/);
    expect(await row("reports")).toHaveTextContent(/No address yet.*Draft$/);
    expect(await row("orders-next")).toHaveTextContent(
      /already in use.*Draft$/,
    );
  });

  it("draws the gate of each state, as a decoration", async () => {
    mock();
    open();
    for (const [name, gate] of [
      ["orders", "ready"],
      ["catalog", "public"],
      ["weather", "waiting"],
      ["payments", "error"],
      ["reports", "draft"],
    ] as const) {
      const drawing = (await row(name)).querySelector("svg");
      expect(drawing).toHaveAttribute("data-gate", gate);
      expect(drawing).toHaveAttribute("aria-hidden", "true");
    }
  });

  it("writes the host once there is more than one", async () => {
    const state = mock();
    open();
    expect(await row("orders")).not.toHaveTextContent("api.example.com");
    cleanup();
    state.apis.find((api) => api.name === "catalog")!.address!.host =
      "partner.example.com";
    open();
    expect(await row("orders")).toHaveTextContent("api.example.com/orders");
    expect(await row("catalog")).toHaveTextContent(
      "partner.example.com/catalog",
    );
  });

  it("leads to the page of an API, and stays next to it with its search", async () => {
    mock();
    const router = open();
    await list();
    await userEvent.type(search(), "orders");
    await userEvent.click(await row("orders"));
    const title = await screen.findByRole("heading", {
      level: 1,
      name: "orders",
    });
    expect(router.state.location.pathname).toBe("/apis/orders");
    await waitFor(() => expect(title).toHaveFocus());
    expect(await row("orders")).toHaveAttribute("aria-current", "page");
    expect(search()).toHaveValue("orders");
    expect(shown()).toEqual(["orders-next", "orders"]);
  });

  it("searches, and keeps the search in the address", async () => {
    mock();
    const router = open();
    await list();
    await userEvent.type(search(), "orders");
    expect(shown()).toEqual(["orders-next", "orders"]);
    expect(router.state.location.search).toBe("?q=orders");
    await userEvent.clear(search());
    expect(shown()).toHaveLength(7);
    expect(router.state.location.search).toBe("");
  });

  it("keeps the cursor where one is typing", async () => {
    mock();
    open();
    await list();
    await userEvent.type(search(), "zz");
    await userEvent.type(search(), "ab", {
      initialSelectionStart: 0,
      initialSelectionEnd: 0,
    });
    expect(search()).toHaveValue("abzz");
  });

  it("starts from the search of the address", async () => {
    mock();
    open("/apis?q=catal");
    await list();
    expect(shown()).toEqual(["catalog"]);
    expect(search()).toHaveValue("catal");
  });

  it("says when nothing matches, and clears", async () => {
    mock();
    const router = open("/apis?q=nothing-like-this");
    expect(await screen.findByText(/No API matches/)).toBeInTheDocument();
    await userEvent.click(
      screen.getByRole("button", { name: "Clear the search" }),
    );
    expect(shown()).toHaveLength(7);
    expect(router.state.location.search).toBe("");
  });

  it("says when there is no API at all, and offers to create one", async () => {
    mock().apis = [];
    open();
    expect(
      await screen.findByRole("heading", { name: "No APIs yet." }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "New API" }));
    expect(
      await screen.findByRole("dialog", { name: "New API" }),
    ).toBeInTheDocument();
  });

  it("keeps New API unavailable, with a reason, for a person who can only read", async () => {
    mock("read-only");
    open();
    await list();
    expectUnavailable(screen.getByRole("button", { name: "New API" }));
    expect(shown()).toHaveLength(7);
    expect(screen.getByText("Read-only access")).toBeInTheDocument();
  });

  it("goes with the keyboard from New API to the search, then to the APIs", async () => {
    mock();
    open();
    await list();
    screen.getByRole("button", { name: "New API" }).focus();
    await userEvent.tab();
    expect(search()).toHaveFocus();
    await userEvent.tab();
    expect(await row("payments")).toHaveFocus();
  });

  it("says that it is loading", async () => {
    mock();
    server.use(
      http.get("/api/v1/apis", async () => {
        await delay("infinite");
        return undefined;
      }),
    );
    open();
    expect(await screen.findByText("Loading APIs…")).toBeInTheDocument();
  });

  it("reports a failure, and reads again when asked", async () => {
    mock();
    server.use(refuse("/api/v1/apis"));
    open();
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("The APIs could not be read");
    expect(alert).toHaveTextContent("Not implemented.");
    server.resetHandlers();
    mock();
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await list()).toBeInTheDocument();
  });
});

describe("API list read again", () => {
  it("follows a change without anyone asking", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const state = mock();
    open();
    const weather = state.apis.find((api) => api.name === "weather")!;
    expect(await row("weather")).toHaveTextContent(/Moving$/);
    weather.status = "ready";
    delete weather.reason;
    delete weather.previousAddress;
    // Sooner than usual, as something is under way.
    await pass(4_000);
    expect(await row("weather")).toHaveTextContent(/Ready$/);
  });

  it("goes on when everything is settled", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const state = mock();
    state.apis = state.apis.filter((api) => api.name === "orders");
    open();
    expect(await row("orders")).toHaveTextContent(/Ready$/);
    state.apis[0]!.status = "error";
    await pass(11_000);
    expect(await row("orders")).toHaveTextContent(/Error$/);
  });

  it("gives up on an answer that does not come", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    mock();
    server.use(
      http.get("/api/v1/apis", async () => {
        await delay("infinite");
        return undefined;
      }),
    );
    open();
    expect(await screen.findByText("Loading APIs…")).toBeInTheDocument();
    // Three attempts, each with its deadline.
    await pass(35_000);
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The server cannot be reached.",
    );
  });

  it("shows no success that it can no longer confirm", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    mock();
    open();
    expect(await row("orders")).toHaveTextContent(/Ready$/);

    server.use(unavailable);
    await pass(11_000);
    expect(await row("orders")).toHaveTextContent(/Unknown$/);
    // A failure stays what it was.
    expect(await row("payments")).toHaveTextContent(/Stopped$/);
    expect(screen.getByText(/could not be read again/)).toHaveTextContent(
      "No cluster.",
    );
    expect(
      screen.getByRole("heading", { name: "What works now is not known." }),
    ).toBeInTheDocument();

    server.resetHandlers();
    mock();
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await pass(100);
    expect(await row("orders")).toHaveTextContent(/Ready$/);
    expect(screen.queryByText(/out of date/)).not.toBeInTheDocument();
  });

  it("does not trust an old answer while the next one is late", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    mock();
    open();
    await list();
    server.use(
      http.get("/api/v1/apis", async () => {
        await delay("infinite");
        return undefined;
      }),
    );
    await pass(26_000);
    expect(screen.getByText(/States may be out of date/)).toBeInTheDocument();
  });
});

describe("next to the list", () => {
  it("counts what is ready", async () => {
    mock();
    open();
    expect(
      await screen.findByRole("heading", { name: "2 of 7 APIs are ready." }),
    ).toBeInTheDocument();
  });

  it("says when everything is ready, and nothing needs a person", async () => {
    const state = mock();
    state.apis = state.apis.filter((api) => api.name === "orders");
    open();
    expect(
      await screen.findByRole("heading", { name: "Your API is ready." }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "What needs you" }),
    ).not.toBeInTheDocument();
  });

  it("names the policy of others and the API, and does not claim to change it", async () => {
    mock();
    open();
    const item = (await needs()).querySelector("li");
    expect(item).toHaveTextContent("payments, stopped");
    expect(item).toHaveTextContent("varco/allow-debug");
    expect(item).toHaveTextContent(
      "Varco removed its own route and did not change the policy.",
    );
    expect(
      within(await needs()).getByRole("link", { name: "payments" }),
    ).toHaveAttribute("href", "/apis/payments");
  });

  it("tells the cause of each in the words of the server", async () => {
    const state = mock();
    const other = state.apis.find((api) => api.name === "weather")!;
    other.status = "error";
    other.reason = { code: "foreignPolicy", message: "Open by the policy x." };
    open();
    const region = await needs();
    expect(within(region).getAllByRole("listitem")).toHaveLength(3);
    expect(region).toHaveTextContent("Open by the policy x.");
    expect(region).toHaveTextContent("already uses this address");
  });

  it("tells the Consumers, the Gateways and the limits", async () => {
    mock();
    open();
    await list();
    expect(await fact("Consumers").findByText("2 Keys active")).toBeVisible();
    expect(
      await fact("Gateways").findByText("agentgateway, core"),
    ).toBeVisible();
    expect(fact("Active rate limits").getByText("1")).toBeVisible();
    expect(
      await fact("Active rate limits").findByText(
        "Counted by each proxy replica",
      ),
    ).toBeVisible();
  });

  it("does not count a rate limit that is only in a draft", async () => {
    const state = mock();
    for (const api of state.apis) {
      delete api.rateLimit;
    }
    state.apis.find((api) => api.name === "reports")!.rateLimit = {
      requests: 5,
      unit: "second",
    };
    open();
    await list();
    expect(fact("Active rate limits").getByText("0")).toBeVisible();
    expect(
      fact("Active rate limits").getByText("No API is limited"),
    ).toBeVisible();
  });

  it("is neutral when the rest could not be read", async () => {
    mock();
    server.use(refuse("/api/v1/consumers"), refuse("/api/v1/gateways"));
    open();
    await list();
    expect(
      await fact("Consumers").findByText("Could not be read"),
    ).toBeVisible();
    expect(
      await fact("Gateways").findByText("Could not be read"),
    ).toBeVisible();
    expect(
      await fact("Active rate limits").findByText(
        "How the Gateway counts could not be read",
      ),
    ).toBeVisible();
    expect(fact("Consumers").queryByText("0")).not.toBeInTheDocument();
  });
});
