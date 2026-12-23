// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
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

afterEach(() => focusManager.setFocused(undefined));

function mock(scenario: MockScenario = "address-change") {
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

/** As when the window gets the focus again a while later. */
function readAgain() {
  vi.spyOn(Date, "now").mockReturnValue(Date.now() + 10_000);
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
}

/** The header is there from the start; the actions only with the API. */
const loaded = () => screen.findByRole("group", { name: "Actions" });
/** Each action is on the page once. */
const action = (name: string) => screen.getByRole("button", { name });
const previous = () => screen.getByRole("group", { name: "Previous address" });
const next = () => screen.getByRole("group", { name: "New address" });
const steps = () => screen.getByRole("list", { name: "Steps of the change" });
const unavailable = (path: string) =>
  http.get(path, () =>
    HttpResponse.json(
      { status: 503, code: "clusterUnavailable", title: "No cluster." },
      { status: 503, headers: { "Content-Type": "application/problem+json" } },
    ),
  );

describe("the page of an API", () => {
  it("says the state in a sentence, and draws the path from the address to the Backend", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    const main = within(screen.getByRole("main"));
    expect(
      main.getByRole("heading", { level: 1, name: "orders" }),
    ).toBeVisible();
    // Only one title of the page: the list next to it gives way.
    expect(main.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(main.getByText(/^Ready\./)).toHaveTextContent(
      "open only to the 2 Consumers below",
    );
    expect(main.getByText("api.example.com/orders")).toBeVisible();
    expect(main.getByText("shop/orders:8080")).toBeVisible();
    expect(main.getByText("A Key is required")).toBeVisible();
    expect(
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole(
        "link",
        { name: /APIs/ },
      ),
    ).toHaveAttribute("href", "/apis");
    for (const name of ["Withdraw", "Delete API"]) {
      expect(action(name)).toBeVisible();
    }
  });

  it("leads from each end of the path to its field", async () => {
    mock("editor");
    const { router } = open("/apis/orders");
    await loaded();
    await userEvent.click(
      screen.getByRole("link", { name: "Change the Backend" }),
    );
    expect(router.state.location.search).toBe("?tab=configuration");
    expect(
      await screen.findByLabelText("Service name", { selector: "input" }),
    ).toHaveFocus();
    await userEvent.click(screen.getByRole("link", { name: "Close" }));
    await userEvent.click(
      screen.getByRole("link", { name: "Change the address" }),
    );
    expect(
      await screen.findByLabelText("Path prefix", { selector: "input" }),
    ).toHaveFocus();
  });

  it("asks for the two ends of an empty draft", async () => {
    mock("editor");
    open("/apis/reports");
    expect(
      await screen.findByRole("link", { name: "Set the address" }),
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "Set the Backend" })).toBeVisible();
    expect(screen.getByText(/^A draft\./)).toBeVisible();
  });

  it("says when a Public API is open to anyone, and calls it without a Key", async () => {
    mock("editor");
    open("/apis/catalog");
    await loaded();
    expect(screen.getByText(/^Ready, and Public/)).toHaveTextContent(
      "without a Key",
    );
    expect(screen.getByText("Public, no Key is asked for")).toBeVisible();
    expect(screen.getByLabelText("Shell")).not.toHaveTextContent(
      "Authorization",
    );
  });

  it("offers no deploy when there is nothing to deploy", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    expect(screen.queryByRole("button", { name: /deploy/i })).toBeNull();
    // Among the settings it is there, and says why it cannot be used.
    await userEvent.click(screen.getByRole("link", { name: "Edit" }));
    await screen.findByRole("form", { name: "Edit orders" });
    expectUnavailable(
      action("Deploy"),
      "There are no pending changes to deploy.",
    );
  });

  it("claims no reason it does not know", async () => {
    const state = mock("editor");
    find(state, "orders").reason = {
      code: "probeFailed",
      message: "A call without a key got through.",
    };
    find(state, "orders").status = "error";
    open("/apis/orders");
    expect(await screen.findByText(/^Stopped/)).toHaveTextContent(
      "A call without a Key got through",
    );
    // No address to call is offered for a route that was taken away.
    expect(screen.queryByRole("heading", { name: "Call it" })).toBeNull();
  });

  it("offers Deploy for a draft, Deploy changes for pending changes and Retry deploy after a failure", async () => {
    mock("editor");
    const draft = open("/apis/reports");
    await loaded();
    expect(action("Deploy")).toBeVisible();
    draft.unmount();

    const pending = open("/apis/payments");
    await loaded();
    expect(action("Deploy changes")).toBeVisible();
    pending.unmount();

    const state = mock("editor");
    Object.assign(find(state, "payments"), {
      pendingChanges: false,
      status: "error",
    });
    open("/apis/payments");
    await loaded();
    expect(action("Retry deploy")).toBeVisible();
  });

  it("puts the way back first, then the actions, the ends of the path and what removes the API", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    const stops = [
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole(
        "link",
      ),
      screen.getByRole("link", { name: "Edit" }),
      screen.getByRole("link", { name: "Change the address" }),
      screen.getByRole("link", { name: "Change the Backend" }),
      action("Grant access"),
      action("Manage web-shop"),
      screen.getByRole("link", { name: "Show YAML" }),
      action("Withdraw"),
      action("Delete API"),
    ];
    for (const [index, stop] of stops.slice(1).entries()) {
      expect(
        Boolean(
          stops[index]!.compareDocumentPosition(stop) &
          Node.DOCUMENT_POSITION_FOLLOWING,
        ),
      ).toBe(true);
    }
  });

  it("asks before withdrawing, traps the focus in the question and gives it back", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    const withdraw = action("Withdraw");
    withdraw.focus();
    await userEvent.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAccessibleName("Withdraw this API?");
    // The focus stays inside the question however far one tabs.
    for (let stop = 0; stop < 5; stop += 1) {
      await userEvent.tab();
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
    }
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(withdraw).toHaveFocus());
  });

  it("gives the focus back after the question about discarding changes", async () => {
    mock("editor");
    open("/apis/payments");
    await loaded();
    const discard = await screen.findByRole("button", {
      name: "Discard changes",
    });
    discard.focus();
    await userEvent.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveAccessibleName("Discard pending changes?");
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(discard).toHaveFocus());
  });

  it("makes the actions readable for a person who can only read", async () => {
    mock("read-only");
    open("/apis/orders");
    await loaded();
    for (const name of ["Withdraw", "Delete API", "Add key"]) {
      expectUnavailable(action(name));
    }
    expect(screen.queryByRole("link", { name: "Edit" })).toBeNull();
    expect(screen.queryByRole("link", { name: /^Change/ })).toBeNull();
  });

  it("has an address for the settings and for the YAML, and keeps the old ones", async () => {
    mock("editor");
    const { router } = open("/apis/orders?tab=access");
    await loaded();
    expect(screen.getByRole("region", { name: "Who has a Key" })).toBeVisible();
    await userEvent.click(screen.getByRole("link", { name: "Show YAML" }));
    expect(router.state.location.search).toBe("?tab=advanced");
    expect(
      await screen.findByRole("region", { name: "YAML of the Api resource" }),
    ).toBeVisible();
    await userEvent.click(screen.getByRole("link", { name: "Close" }));
    expect(router.state.location.search).toBe("");
    await userEvent.click(screen.getByRole("link", { name: "Edit" }));
    expect(router.state.location.search).toBe("?tab=configuration");
    expect(
      await screen.findByRole("form", { name: "Edit orders" }),
    ).toBeVisible();
  });

  it("opens the History of the API", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    await userEvent.click(
      screen.getByRole("link", { name: "History of this API" }),
    );
    expect(await screen.findByLabelText("Resource name")).toHaveValue("orders");
    expect(screen.getByLabelText("Resource type")).toHaveValue("api");
  });

  it("links each Consumer with an Access to its page", async () => {
    mock("editor");
    open("/apis/orders");
    const who = await screen.findByRole("region", { name: "Who has a Key" });
    expect(within(who).getByRole("link", { name: "web-shop" })).toHaveAttribute(
      "href",
      "/consumers/web-shop",
    );
  });

  it("shows a loading state, then the API", async () => {
    mock("editor");
    server.use(
      http.get("/api/v1/apis/orders", async () => {
        await delay(150);
        return HttpResponse.json(
          createState("editor").apis.find((api) => api.name === "orders"),
        );
      }),
    );
    open("/apis/orders");
    expect(await screen.findByText("Loading…")).toBeInTheDocument();
    await loaded();
    expect(screen.queryByText("Loading…")).not.toBeInTheDocument();
  });
});

describe("the address change panel", () => {
  it("is not there without a change", async () => {
    mock("editor");
    open("/apis/orders");
    await loaded();
    expect(
      screen.queryByRole("heading", { name: /Address change/ }),
    ).not.toBeInTheDocument();
  });

  it("waits for the Gateway: the old address answers, the new one is not accepted yet", async () => {
    mock();
    open("/apis/moving-prepare");
    expect(
      await screen.findByRole("heading", {
        name: "Address change in progress",
      }),
    ).toBeVisible();
    expect(
      within(previous()).getByText("api.example.com/moving-prepare"),
    ).toBeVisible();
    expect(within(previous()).getByText(/still answering/i)).toBeVisible();
    expect(
      within(previous()).getByText(/Gateway gateways\/public/),
    ).toBeVisible();
    // The protocol of the host, from the Gateway.
    expect(within(previous()).getByText(/HTTPS/)).toBeVisible();
    expect(
      within(next()).getByText("partner.example.com/moving-prepare"),
    ).toBeVisible();
    expect(within(next()).getByText(/waiting for the Gateway/i)).toBeVisible();

    const items = within(steps()).getAllByRole("listitem");
    expect(items).toHaveLength(4);
    expect(items[0]).toHaveTextContent("New route and policy written");
    expect(items[0]).toHaveTextContent("Done");
    expect(items[1]).toHaveTextContent("Statuses accepted");
    expect(items[1]).toHaveTextContent("Waiting for it");
    expect(items[2]).toHaveTextContent("Request without a Key gets 401");
    expect(items[2]).toHaveTextContent("Not yet");
    expect(items[3]).toHaveTextContent("Previous address removed");
    expect(items[3]).toHaveTextContent(/At least 10 s with both answering/i);
    expect(items[3]).toHaveTextContent("Not yet");
  });

  it("says what happens next without promising there is no interruption", async () => {
    mock();
    open("/apis/moving-prepare");
    await screen.findByRole("heading", { name: "Address change in progress" });
    expect(
      screen.getByText(/removed only after the new one is verified/),
    ).toBeVisible();
    expect(screen.getAllByText(/at least 10 s/i).length).toBeGreaterThan(0);
    expect(screen.getByText(/answers 404, without a redirect/)).toBeVisible();
    expect(screen.getByText(/Keys and Accesses apply to both/)).toBeVisible();
    expect(
      screen.getByText(/not a promise that no request fails/),
    ).toBeVisible();
    expect(screen.getByText(/1 change out of 16/)).toBeVisible();
    const panel = screen.getByRole("region", {
      name: "Address change in progress",
    });
    expect(panel).not.toHaveTextContent(
      /zero.downtime|instant|without interruption/i,
    );
  });

  it("claims nothing it cannot prove while the new address is being verified", async () => {
    mock();
    open("/apis/moving-verify");
    expect(
      await screen.findByRole("heading", {
        name: "Address change in progress",
      }),
    ).toBeVisible();
    expect(within(next()).getByText(/being verified/i)).toBeVisible();
    const items = within(steps()).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("Not reported");
    expect(items[1]).toHaveTextContent("Not reported");
    expect(items[2]).toHaveTextContent("Not reported");
    for (const item of items) {
      expect(item).not.toHaveTextContent("Done");
    }
    // The words of Varco about it are on the page.
    expect(
      screen.getByText(
        /The new address is prepared; the previous one is removed/,
      ),
    ).toBeVisible();
  });

  it("goes away once the previous address is removed, and the API is Ready", async () => {
    const state = mock();
    open("/apis/moving-verify");
    await screen.findByRole("heading", { name: "Address change in progress" });
    const api = find(state, "moving-verify");
    api.status = "ready";
    delete api.reason;
    delete api.previousAddress;
    readAgain();
    await waitFor(() =>
      expect(
        screen.queryByRole("heading", { name: "Address change in progress" }),
      ).not.toBeInTheDocument(),
    );
    expect(await screen.findByText(/^Ready\./)).toBeVisible();
    expect(screen.queryByText(/still answering/i)).not.toBeInTheDocument();
  });

  it("shows the error, says the previous address keeps answering, and what to do", async () => {
    mock();
    open("/apis/moving-failed");
    expect(
      await screen.findByRole("heading", { name: "Address change failed" }),
    ).toBeVisible();
    expect(within(previous()).getByText(/still answering/i)).toBeVisible();
    expect(within(next()).getByText(/could not be prepared/i)).toBeVisible();
    expect(
      screen.getByText(/could not be prepared, so nothing was taken away/),
    ).toBeVisible();
    expect(screen.getByText(/with no time limit/)).toBeVisible();
    expect(
      screen.getByText(/or withdraw the API to remove both/),
    ).toBeVisible();
    expect(
      within(
        screen.getByRole("region", { name: "Address change failed" }),
      ).getByRole("link", { name: "the settings" }),
    ).toHaveAttribute("href", "/apis/moving-failed?tab=configuration");
    // The cause and its remedy are those of the error of the API.
    expect(
      screen.getByRole("heading", { name: "This API is in error" }),
    ).toBeVisible();
    expect(screen.getByText(/already holds partner.example.com/)).toBeVisible();
    // Which step failed is not known, so no step is drawn.
    expect(
      screen.queryByRole("list", { name: "Steps of the change" }),
    ).not.toBeInTheDocument();
    expect(action("Retry deploy")).toBeVisible();
  });

  it("does not ask a Public API for the request without a key", async () => {
    const state = mock();
    const api = find(state, "moving-verify");
    api.protection = "public";
    api.deployedSpec = { ...api.deployedSpec!, protection: "public" };
    api.draft = api.deployedSpec;
    open("/apis/moving-verify");
    await screen.findByRole("heading", { name: "Address change in progress" });
    const items = within(steps()).getAllByRole("listitem");
    expect(items[2]).toHaveTextContent("Request without a Key");
    expect(items[2]).toHaveTextContent("Not needed");
  });

  it("is also over the settings, with the cause, and not over the YAML", async () => {
    mock();
    const { router } = open("/apis/moving-prepare?tab=configuration");
    expect(
      await screen.findByRole("heading", {
        name: "Address change in progress",
      }),
    ).toBeVisible();
    expect(
      screen.getByText(
        "Waiting for the Gateway to accept the HTTPRoute moving-prepare-b.",
      ),
    ).toBeVisible();
    await userEvent.click(screen.getByRole("link", { name: "Close" }));
    await userEvent.click(screen.getByRole("link", { name: "Show YAML" }));
    expect(router.state.location.search).toBe("?tab=advanced");
    expect(
      screen.queryByRole("heading", { name: "Address change in progress" }),
    ).not.toBeInTheDocument();
  });

  it("keeps the HTTPS note of the host in Configuration", async () => {
    mock();
    open("/apis/moving-prepare?tab=configuration");
    expect(await screen.findByTestId("https-host")).toHaveTextContent(
      "This host is served with HTTPS",
    );
  });

  it("says that it is an old reading when the API cannot be read again", async () => {
    mock();
    open("/apis/moving-verify");
    await screen.findByRole("heading", { name: "Address change in progress" });
    server.use(unavailable("/api/v1/apis/moving-verify"));
    readAgain();
    expect(
      await screen.findByRole("heading", {
        name: "At the last read: address change in progress",
      }),
    ).toBeVisible();
    expect(screen.getByText(/may be out of date/)).toBeVisible();
  });

  it("tells that Withdraw takes both addresses away", async () => {
    mock();
    open("/apis/moving-verify");
    await screen.findByRole("heading", { name: "Address change in progress" });
    await userEvent.click(action("Withdraw"));
    expect(
      within(screen.getByRole("dialog")).getByText(
        /The previous address, which still answers, goes with it/,
      ),
    ).toBeVisible();
  });

  it("shows the preparation of a Gateway change when the previous address is on another Gateway", async () => {
    const state = mock();
    find(state, "moving-verify").previousAddress = {
      gateway: { namespace: "gateways", name: "internal" },
      host: "internal.example.com",
      pathPrefix: "/moving-verify",
    };
    open("/apis/moving-verify");
    await screen.findByRole("heading", { name: "Address change in progress" });
    expect(
      within(previous()).getByText(/Gateway gateways\/internal/),
    ).toBeVisible();
    expect(within(previous()).getByText(/HTTP$/)).toBeVisible();
    expect(within(next()).getByText(/Gateway gateways\/public/)).toBeVisible();
  });
});
