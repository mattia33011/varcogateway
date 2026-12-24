// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

beforeEach(() => window.sessionStorage.clear());

function mock(scenario: MockScenario = "environments") {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter: 60_000 }));
  return state;
}
const find = (state: ReturnType<typeof mock>, name: string) =>
  state.apis.find((api) => api.name === name)!;

function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return { router, ...render(<App router={router} />) };
}

const box = async () =>
  within(await screen.findByRole("region", { name: "Environments" }));
const dialog = async () => within(await screen.findByRole("dialog"));

describe("promotion", () => {
  it("makes a new API with what is deployed, and asks for its Backend", async () => {
    const state = mock();
    const orders = find(state, "orders");
    state.apis = state.apis.filter(({ name }) => name !== "orders-production");
    orders.pendingChanges = true;
    orders.draft = { ...orders.draft, timeoutSeconds: 99 };
    const { router } = open("/apis/orders");
    const shown = await box();
    expect(shown.getByText("No API there follows this one yet.")).toBeVisible();
    await userEvent.click(
      shown.getByRole("button", { name: "Promote to production" }),
    );
    const asked = await dialog();
    expect(asked.getByText(/changes that are not deployed/)).toBeVisible();
    // The only Gateway and the only host need no choice.
    expect(asked.getByLabelText("Gateway")).toHaveValue("gateways/production");
    expect(asked.getByLabelText("Host")).toHaveValue("live.example.com");
    await userEvent.clear(asked.getByLabelText("Name"));
    await userEvent.click(asked.getByRole("button", { name: "Create draft" }));
    expect(asked.getByRole("alert")).toBeVisible();
    await userEvent.type(asked.getByLabelText("Name"), "orders-live");
    await userEvent.click(asked.getByRole("button", { name: "Create draft" }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis/orders-live"),
    );
    expect(router.state.location.search).toBe("?tab=configuration");
    const { draft } = find(state, "orders-live");
    expect(draft.address?.pathPrefix).toBe("/orders");
    expect(draft.timeoutSeconds).toBeUndefined();
    expect(draft.backend).toBeUndefined();
  });

  it("compares the two APIs, and promotes again to the same one", async () => {
    const state = mock();
    const { router } = open("/apis/orders");
    const shown = await box();
    expect(shown.getByText(/is behind by 1 setting\./)).toBeVisible();
    const table = await shown.findByRole("table", {
      name: "Differences between staging and production",
    });
    expect(table).toHaveTextContent("Rate limit");
    expect(table).toHaveTextContent("100");
    expect(table).toHaveTextContent("20");
    await userEvent.click(
      shown.getByRole("button", { name: "Promote to production" }),
    );
    const asked = await dialog();
    expect(asked.queryByLabelText("Name")).not.toBeInTheDocument();
    expect(
      await asked.findByRole("table", {
        name: "Changes to the draft of orders-production",
      }),
    ).toBeVisible();
    await userEvent.click(
      asked.getByRole("button", { name: "Write the draft" }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis/orders-production"),
    );
    const target = find(state, "orders-production");
    expect(target.draft.rateLimit?.requests).toBe(100);
    expect(target.draft.address?.host).toBe("live.example.com");
    // Nothing is deployed by a promotion.
    expect(target.deployedSpec?.rateLimit?.requests).toBe(20);
    expect(await screen.findByText(/1 setting differs/)).toBeVisible();
  });

  it("offers an API that exists, and says that it follows from now on", async () => {
    const state = mock();
    delete find(state, "orders-production").promotedFrom;
    open("/apis/orders");
    await userEvent.click(
      (await box()).getByRole("button", { name: "Promote to production" }),
    );
    const asked = await dialog();
    await userEvent.selectOptions(
      asked.getByLabelText("Promote to"),
      "orders-production",
    );
    expect(asked.getByText(/From now on orders-production/)).toBeVisible();
    await userEvent.click(
      asked.getByRole("button", { name: "Write the draft" }),
    );
    await waitFor(() =>
      expect(find(state, "orders-production").promotedFrom?.apiName).toBe(
        "orders",
      ),
    );
  });

  it("tells why an API is not promoted", async () => {
    mock();
    open("/apis/payments");
    const shown = await box();
    expect(
      shown.getByRole("button", { name: /Promote to production/ }),
    ).toHaveAttribute("aria-disabled", "true");
    expect(shown.getAllByText(/The API is not ready/)[0]).toBeVisible();
  });

  it("says that something changed, and keeps the dialog", async () => {
    const state = mock();
    open("/apis/orders");
    await userEvent.click(
      (await box()).getByRole("button", { name: "Promote to production" }),
    );
    const asked = await dialog();
    find(state, "orders-production").draftRevision = "7";
    await userEvent.click(
      asked.getByRole("button", { name: "Write the draft" }),
    );
    expect(await asked.findByRole("alert")).toHaveTextContent(
      "nothing was written",
    );
  });

  it("is not there without environments", async () => {
    mock("editor");
    open("/apis/orders");
    await screen.findByRole("heading", { level: 1, name: "orders" });
    expect(
      screen.queryByRole("region", { name: "Environments" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Environment")).not.toBeInTheDocument();
    expect(screen.queryByText("All environments")).not.toBeInTheDocument();
  });
});

describe("the list", () => {
  it("is narrowed to an environment, and keeps what has none", async () => {
    mock();
    open("/apis");
    const list = within(
      await screen.findByRole("region", { name: "List of APIs" }),
    );
    await userEvent.selectOptions(
      await list.findByLabelText("Environment"),
      "production",
    );
    expect(list.getByRole("link", { name: /orders-production/ })).toBeVisible();
    // A draft without a Gateway is still to be placed.
    expect(list.getByRole("link", { name: /reports/ })).toBeVisible();
    expect(
      list.queryByRole("link", { name: /catalog/ }),
    ).not.toBeInTheDocument();
  });
});

describe("Keys", () => {
  it("asks which environment a new Key opens", async () => {
    const state = mock();
    open("/consumers/web-shop");
    const keys = within(
      await screen.findByRole("list", { name: "Keys of web-shop" }),
    );
    expect(keys.getByText("staging")).toBeVisible();
    expect(keys.getByText("production")).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Create Key" }));
    const asked = await dialog();
    await userEvent.click(asked.getByRole("button", { name: "Create key" }));
    expect(asked.getByRole("alert")).toHaveTextContent(
      "Choose an environment.",
    );
    await userEvent.selectOptions(
      asked.getByLabelText("Environment"),
      "production",
    );
    await userEvent.click(asked.getByRole("button", { name: "Create key" }));
    expect(await asked.findByText(/was created/)).toBeVisible();
    const shop = state.consumers.find(({ name }) => name === "web-shop")!;
    expect(shop.keys.at(-1)?.environment).toBe("production");
  });

  it("proposes the environment of the API", async () => {
    mock();
    open("/apis/orders-production");
    await userEvent.click(
      await screen.findByRole("button", { name: "Manage web-shop" }),
    );
    await userEvent.click(screen.getByRole("button", { name: "New key" }));
    expect((await dialog()).getByLabelText("Environment")).toHaveValue(
      "production",
    );
  });

  it("can give an environment to a Key that opened all of them", async () => {
    const state = mock();
    open("/consumers/back-office");
    expect(await screen.findByText("All environments")).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: /^Replace key/ }));
    const asked = await dialog();
    await userEvent.selectOptions(
      asked.getByLabelText("Environment"),
      "staging",
    );
    await userEvent.click(
      asked.getByRole("button", { name: "Create the new Key" }),
    );
    expect(await asked.findByText(/was created/)).toBeVisible();
    const keys = state.consumers.find(
      ({ name }) => name === "back-office",
    )!.keys;
    expect(keys.map(({ environment }) => environment)).toEqual([
      undefined,
      "staging",
    ]);
  });
});
