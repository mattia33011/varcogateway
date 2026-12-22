// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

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

const table = () => screen.findByRole("table", { name: "APIs" });
const row = async (name: string) => {
  const tr = (await table())
    .querySelector(`a[href="/apis/${name}"]`)
    ?.closest("tr");
  if (!tr) {
    throw new Error(`There is no row for ${name}.`);
  }
  return within(tr);
};
const card = (name: string) => within(screen.getByRole("group", { name }));
const pill = (name: string) =>
  within(screen.getByRole("group", { name: "Filter" })).getByRole("button", {
    name: new RegExp(`^${name} \\d+$`),
  });
const never = http.get("/api/v1/apis", async () => {
  await delay("infinite");
  return undefined;
});
const refuse = (path: string) =>
  http.get(path, () =>
    HttpResponse.json(
      { status: 501, code: "internal", title: "Not implemented." },
      { status: 501, headers: { "Content-Type": "application/problem+json" } },
    ),
  );

describe("API table", () => {
  it("shows a ready API with its backend, limit and Protected badge", async () => {
    mock();
    open();
    const orders = await row("orders");
    expect(orders.getByText("api.example.com/orders")).toBeInTheDocument();
    expect(orders.getByText("shop/orders:8080")).toBeInTheDocument();
    expect(orders.getByText("100 / s")).toBeInTheDocument();
    expect(orders.getByText("Protected")).toBeInTheDocument();
    expect(orders.getByText("Ready")).toBeInTheDocument();
  });

  it("shows no limit as a dash a screen reader can name", async () => {
    mock();
    open();
    const catalog = await row("catalog");
    expect(catalog.getByText("No limit")).toHaveClass("sr-only");
    expect(catalog.getAllByText("Public")).toHaveLength(2);
  });

  it("strikes the old address while an address changes", async () => {
    mock();
    open();
    const weather = await row("weather");
    const old = weather.getByText("api.example.com/forecast");
    expect(old.closest("s")).not.toBeNull();
    expect(
      weather.getByText(/Previous address, still answering/),
    ).toBeInTheDocument();
    expect(
      weather.getByText("api.example.com/weather").closest("s"),
    ).toBeNull();
    expect(weather.getByText("Waiting")).toBeInTheDocument();
  });

  it("shows an external host as the backend", async () => {
    mock();
    open();
    const weather = await row("weather");
    expect(weather.getByText("weather.example.com:443")).toBeInTheDocument();
    expect(weather.getByText("External host")).toBeInTheDocument();
  });

  it("shows an error with its reason", async () => {
    mock();
    open();
    const payments = await row("payments");
    expect(payments.getByText("Error")).toBeInTheDocument();
    expect(payments.getByText(/without a key/)).toBeInTheDocument();
    expect(payments.getByText("No limit")).toBeInTheDocument();
  });

  it("shows a draft without address or backend", async () => {
    mock();
    open();
    const reports = await row("reports");
    expect(reports.getByText("Draft")).toBeInTheDocument();
    expect(reports.getByText("No address yet")).toBeInTheDocument();
    expect(reports.getByText("No backend yet")).toBeInTheDocument();
  });

  it("shows the backend of a draft in a Service", async () => {
    mock();
    open();
    expect(
      (await row("orders-next")).getByText("analytics/orders:9000"),
    ).toBeInTheDocument();
  });

  it("has a real link in the name cell, and the row leads there too", async () => {
    mock();
    const router = open();
    const orders = await row("orders");
    expect(orders.getByRole("link", { name: "orders" })).toHaveAttribute(
      "href",
      "/apis/orders",
    );
    await userEvent.click(orders.getByText("shop/orders:8080"));
    expect(router.state.location.pathname).toBe("/apis/orders");
  });

  it("scrolls inside its own region, which the keyboard can reach", async () => {
    mock();
    open();
    await table();
    const region = screen.getByRole("region", { name: "APIs table" });
    expect(region).toHaveAttribute("tabindex", "0");
    expect(region).toHaveClass("overflow-x-auto");
  });
});

describe("filters with counts", () => {
  it("counts every pill", async () => {
    mock();
    open();
    await table();
    expect(pill("All")).toHaveTextContent("All 7");
    expect(pill("Ready")).toHaveTextContent("Ready 2");
    expect(pill("Waiting")).toHaveTextContent("Waiting 2");
    expect(pill("Error")).toHaveTextContent("Error 1");
    expect(pill("Draft")).toHaveTextContent("Draft 2");
    expect(pill("Needs attention")).toHaveTextContent("Needs attention 3");
  });

  it("filters by status and with the search together", async () => {
    mock();
    const router = open();
    await table();
    await userEvent.click(pill("Ready"));
    expect(router.state.location.search).toBe("?filter=ready");
    expect(screen.getAllByRole("rowheader")).toHaveLength(2);
    await userEvent.type(
      screen.getByRole("searchbox", { name: "Search APIs" }),
      "cat",
    );
    const rows = screen.getAllByRole("rowheader");
    expect(rows).toHaveLength(1);
    expect(rows[0]).toHaveTextContent("catalog");
    // The counts do not follow the search.
    expect(pill("Ready")).toHaveTextContent("Ready 2");
  });

  it("filters Waiting and Error", async () => {
    mock();
    open();
    await table();
    await userEvent.click(pill("Waiting"));
    const names = screen
      .getAllByRole("rowheader")
      .map((item) => item.querySelector("a")?.textContent);
    expect(names).toEqual(["weather", "legacy"]);
    await userEvent.click(pill("Error"));
    expect(screen.getAllByRole("rowheader")).toHaveLength(1);
  });

  it("is operable with Enter and Space", async () => {
    mock();
    open();
    await table();
    pill("Error").focus();
    await userEvent.keyboard("{Enter}");
    expect(pill("Error")).toHaveAttribute("aria-pressed", "true");
    pill("Ready").focus();
    await userEvent.keyboard(" ");
    expect(pill("Ready")).toHaveAttribute("aria-pressed", "true");
    expect(pill("Error")).toHaveAttribute("aria-pressed", "false");
  });
});

describe("keyboard", () => {
  it("goes through the search, the filters, then the rows", async () => {
    mock();
    open();
    await table();
    const search = screen.getByRole("searchbox", { name: "Search APIs" });
    search.focus();
    const order: string[] = [];
    for (let step = 0; step < 6 + 1; step++) {
      await userEvent.tab();
      order.push(document.activeElement?.textContent ?? "");
    }
    expect(
      order.slice(0, 6).map((text) => text.replace(/\s*\d+$/, "")),
    ).toEqual(["All", "Ready", "Waiting", "Error", "Draft", "Needs attention"]);
    // Next comes the scrolling frame of the table, then the links of the rows.
    await userEvent.tab();
    expect(document.activeElement).toHaveAttribute("href", "/apis/orders");
  });
});

describe("summary", () => {
  it("tells Ready out of the total, with the others in words", async () => {
    mock();
    open();
    await table();
    const apis = card("APIs Ready");
    expect(apis.getByText("2")).toBeInTheDocument();
    expect(apis.getByText("/ 7")).toBeInTheDocument();
    expect(apis.getByText("2 Waiting · 1 Error · 2 Draft")).toBeInTheDocument();
  });

  it("tells the Consumers and their Keys", async () => {
    mock();
    open();
    await table();
    const consumers = card("Consumers");
    expect(await consumers.findByText("2")).toBeInTheDocument();
    expect(consumers.getByText("2 Keys active")).toBeInTheDocument();
  });

  it("tells the Gateways and their drivers", async () => {
    mock();
    open();
    await table();
    const gateways = card("Gateways");
    expect(await gateways.findByText("2")).toBeInTheDocument();
    expect(gateways.getByText("agentgateway, core")).toBeInTheDocument();
  });

  it("counts the rate limits and says they are counted per replica", async () => {
    mock();
    open();
    await table();
    const limits = card("Active rate limits");
    expect(limits.getByText("1")).toBeInTheDocument();
    expect(
      await limits.findByText("Counted by each proxy replica"),
    ).toBeInTheDocument();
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
    await table();
    const limits = card("Active rate limits");
    expect(limits.getByText("0")).toBeInTheDocument();
    expect(limits.getByText("No API is limited")).toBeInTheDocument();
  });

  it("is neutral while it loads", async () => {
    mock();
    server.use(
      never,
      http.get("/api/v1/consumers", () => delay("infinite")),
    );
    open();
    await screen.findByText("Loading APIs…");
    expect(card("APIs Ready").getByText("Loading…")).toBeInTheDocument();
    expect(
      card("Active rate limits").getByText("Waiting for the APIs"),
    ).toBeInTheDocument();
    expect(await card("Consumers").findByText("Loading…")).toBeInTheDocument();
  });

  it("is neutral when the data could not be read", async () => {
    mock();
    server.use(refuse("/api/v1/consumers"), refuse("/api/v1/gateways"));
    open();
    await table();
    expect(
      await card("Consumers").findByText("Could not be read"),
    ).toBeInTheDocument();
    expect(
      await card("Gateways").findByText("Could not be read"),
    ).toBeInTheDocument();
    expect(
      await card("Active rate limits").findByText(
        "How the Gateway counts could not be read",
      ),
    ).toBeInTheDocument();
    expect(card("Consumers").queryByText("0")).not.toBeInTheDocument();
  });

  it("says that the list could not be read", async () => {
    mock();
    server.use(refuse("/api/v1/apis"));
    open();
    await screen.findByRole("heading", { name: "The APIs could not be read" });
    expect(
      card("APIs Ready").getByText("The APIs could not be read"),
    ).toBeInTheDocument();
  });

  it("shows zeroes with no APIs", async () => {
    const state = mock();
    state.apis = [];
    state.consumers = [];
    open();
    await screen.findByRole("heading", { name: "No APIs yet" });
    expect(card("APIs Ready").getByText("/ 0")).toBeInTheDocument();
    expect(card("APIs Ready").getByText("No APIs yet")).toBeInTheDocument();
    expect(
      await card("Consumers").findByText("0 Keys active"),
    ).toBeInTheDocument();
  });
});

describe("policy of others", () => {
  it("names the policy and the API, and does not claim to change it", async () => {
    mock();
    open();
    await table();
    const banner = screen.getByRole("alert");
    expect(banner).toHaveTextContent("payments");
    expect(banner).toHaveTextContent("varco/allow-debug");
    expect(banner).toHaveTextContent(
      "Varco removed its own route and did not change the policy.",
    );
    expect(
      within(banner).getByRole("link", { name: "View details of payments" }),
    ).toHaveAttribute("href", "/apis/payments");
  });

  it("lists every API when there are several", async () => {
    const state = mock();
    const payments = state.apis.find((api) => api.name === "payments")!;
    const other = state.apis.find((api) => api.name === "weather")!;
    other.status = "error";
    other.reason = { code: "foreignPolicy", message: "Open by the policy x." };
    open();
    await table();
    const banner = screen.getByRole("alert");
    expect(
      within(banner).getByRole("heading", {
        name: "Policies of others are in the way of 2 APIs",
      }),
    ).toBeInTheDocument();
    expect(within(banner).getAllByRole("listitem")).toHaveLength(2);
    expect(banner).toHaveTextContent("Open by the policy x.");
    expect(payments.status).toBe("error");
  });

  it("is absent when no API is in error because of a policy", async () => {
    const state = mock();
    state.apis = state.apis.filter((api) => api.name !== "payments");
    open();
    await table();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("states", () => {
  it("offers to create the first API", async () => {
    mock().apis = [];
    open();
    await screen.findByRole("heading", { name: "No APIs yet" });
    await userEvent.click(
      screen.getByRole("button", { name: "Create the first API" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "New API" }),
    ).toBeInTheDocument();
  });

  it("keeps New API unavailable with a reason for a person who can only read", async () => {
    mock("read-only");
    open();
    await table();
    const button = screen.getByRole("button", { name: "New API" });
    expect(button).toHaveAttribute("aria-disabled", "true");
    button.focus();
    expect(button).toHaveFocus();
    expect(button).toHaveAccessibleDescription(/./);
    // The table and the summary are there to read.
    expect(screen.getAllByRole("rowheader")).toHaveLength(7);
    expect(card("APIs Ready")).toBeTruthy();
  });

  it("keeps the unavailable button of the empty state with its reason", async () => {
    mock("read-only").apis = [];
    open();
    await screen.findByRole("heading", { name: "No APIs yet" });
    expect(
      screen.getByRole("button", { name: "Create the first API" }),
    ).toHaveAttribute("aria-disabled", "true");
  });
});
