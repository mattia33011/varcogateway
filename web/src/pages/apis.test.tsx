// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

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

const list = () => screen.findByRole("table", { name: "APIs" });
const row = async (name: string) => {
  const link = (await list()).querySelector(`a[href="/apis/${name}"]`);
  const tr = link?.closest("tr");
  if (!(tr instanceof HTMLElement)) {
    throw new Error(`There is no row for ${name}.`);
  }
  return within(tr);
};
const shown = () =>
  within(screen.getByRole("table", { name: "APIs" }))
    .getAllByRole("rowheader")
    .map((header) =>
      header.querySelector("a")?.getAttribute("href")?.slice("/apis/".length),
    );
const filter = (name: string) =>
  within(screen.getByRole("group", { name: "Filter" })).getByRole("button", {
    name: new RegExp(`^${name}( \\d+)?$`),
  });
const search = () => screen.getByRole("searchbox", { name: "Search APIs" });

const unavailable = http.get("/api/v1/apis", () =>
  HttpResponse.json(
    { status: 503, code: "clusterUnavailable", title: "No cluster." },
    { status: 503, headers: { "Content-Type": "application/problem+json" } },
  ),
);
const notImplemented = http.get("/api/v1/apis", () =>
  HttpResponse.json(
    { status: 501, code: "internal", title: "Not implemented." },
    { status: 501, headers: { "Content-Type": "application/problem+json" } },
  ),
);

/** Lets time pass, with the answers that come meanwhile. */
const pass = (milliseconds: number) =>
  act(() => vi.advanceTimersByTimeAsync(milliseconds));

describe("API list", () => {
  it("shows every API with its address, state and accesses", async () => {
    mock();
    open();
    const orders = await row("orders");
    expect(orders.getByText("api.example.com/orders")).toBeInTheDocument();
    expect(orders.getByText("Ready")).toBeInTheDocument();
    expect(orders.getByText("2 Accesses")).toBeInTheDocument();

    const payments = await row("payments");
    expect(payments.getByText("Error")).toBeInTheDocument();
    expect(payments.getByText("Pending changes")).toBeInTheDocument();
    expect(payments.getByText(/without a key/)).toBeInTheDocument();

    expect((await row("catalog")).getAllByText("Public")).toHaveLength(2);
    expect((await row("weather")).getByText("Waiting")).toBeInTheDocument();
    expect((await row("legacy")).getByText("Deleting")).toBeInTheDocument();

    const reports = await row("reports");
    expect(reports.getByText("Draft")).toBeInTheDocument();
    expect(reports.getByText("No address yet")).toBeInTheDocument();

    expect(
      (await row("orders-next")).getByText(/already uses this address/),
    ).toBeInTheDocument();
    expect(screen.getByText("7 APIs, 3 need attention.")).toBeInTheDocument();
  });

  it("leads to the page of an API", async () => {
    mock();
    const router = open();
    await userEvent.click(
      (await list()).querySelector('a[href="/apis/orders"]')!,
    );
    expect(
      await screen.findByRole("heading", { level: 1, name: "orders" }),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/apis/orders");
  });

  it("searches, and keeps the search in the address", async () => {
    mock();
    const router = open();
    await list();
    await userEvent.type(search(), "orders");
    expect(shown()).toEqual(["orders", "orders-next"]);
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

  it("filters what needs attention, and the drafts", async () => {
    mock();
    const router = open();
    await list();
    expect(filter("All")).toHaveAttribute("aria-pressed", "true");

    await userEvent.click(filter("Needs attention"));
    expect(shown()).toEqual(["payments", "weather", "legacy"]);
    expect(filter("Needs attention")).toHaveAttribute("aria-pressed", "true");
    expect(router.state.location.search).toBe("?filter=attention");

    await userEvent.click(filter("Draft"));
    expect(shown()).toEqual(["reports", "orders-next"]);

    await userEvent.click(filter("All"));
    expect(router.state.location.search).toBe("");
  });

  it("starts from the search and filter of the address", async () => {
    mock();
    open("/apis?filter=drafts&q=next");
    await list();
    expect(shown()).toEqual(["orders-next"]);
    expect(search()).toHaveValue("next");
    expect(filter("Draft")).toHaveAttribute("aria-pressed", "true");
  });

  it("says when nothing matches, and clears", async () => {
    mock();
    const router = open("/apis?filter=drafts&q=payments");
    expect(
      await screen.findByRole("heading", { name: "No APIs match" }),
    ).toBeInTheDocument();
    await userEvent.click(
      screen.getByRole("button", { name: "Clear search and filter" }),
    );
    expect(shown()).toHaveLength(7);
    expect(router.state.location.search).toBe("");
  });

  it("says when nothing needs attention", async () => {
    const state = mock();
    state.apis = state.apis.filter((api) => api.name === "orders");
    open("/apis?filter=attention");
    expect(
      await screen.findByRole("heading", { name: "Nothing needs attention" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("1 API, none needs attention."),
    ).toBeInTheDocument();
  });

  it("says when there is no API at all", async () => {
    mock().apis = [];
    open();
    expect(
      await screen.findByRole("heading", { name: "No APIs yet" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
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
    server.use(notImplemented);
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
    expect((await row("weather")).getByText("Waiting")).toBeInTheDocument();
    weather.status = "ready";
    delete weather.reason;
    // Sooner than usual, as something is under way.
    await pass(4_000);
    expect((await row("weather")).getByText("Ready")).toBeInTheDocument();
  });

  it("goes on when everything is settled", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const state = mock();
    state.apis = state.apis.filter((api) => api.name === "orders");
    open();
    expect((await row("orders")).getByText("Ready")).toBeInTheDocument();
    state.apis[0]!.status = "error";
    await pass(11_000);
    expect((await row("orders")).getByText("Error")).toBeInTheDocument();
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
    expect((await row("orders")).getByText("Ready")).toBeInTheDocument();

    server.use(unavailable);
    await pass(11_000);
    const orders = await row("orders");
    expect(orders.queryByText("Ready")).not.toBeInTheDocument();
    expect(orders.getByText("Unknown")).toBeInTheDocument();
    expect(orders.getByText("Last read: Ready")).toBeInTheDocument();
    // A failure stays what it was.
    expect((await row("payments")).getByText("Error")).toBeInTheDocument();
    expect(screen.getByText(/could not be read again/)).toHaveTextContent(
      "No cluster.",
    );
    expect(screen.getByText("7 APIs.")).toBeInTheDocument();

    server.resetHandlers();
    mock();
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    await pass(100);
    expect((await row("orders")).getByText("Ready")).toBeInTheDocument();
    expect(screen.queryByText(/out of date/)).not.toBeInTheDocument();
  });

  it("does not trust an old answer while the next one is late", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    mock();
    open("/apis?filter=attention");
    await list();
    server.use(
      http.get("/api/v1/apis", async () => {
        await delay("infinite");
        return undefined;
      }),
    );
    await pass(26_000);
    expect(screen.getByText(/Statuses may be out of date/)).toBeInTheDocument();
  });

  it("does not claim that nothing needs attention from an old answer", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const state = mock();
    state.apis = state.apis.filter((api) => api.name === "orders");
    open("/apis?filter=attention");
    await screen.findByRole("heading", { name: "Nothing needs attention" });
    server.use(unavailable);
    await pass(11_000);
    expect(
      screen.queryByRole("heading", { name: "Nothing needs attention" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("heading", {
        name: "Nothing needed attention at the last read",
      }),
    ).toBeInTheDocument();
  });
});
