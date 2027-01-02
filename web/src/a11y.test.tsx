// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import axe from "axe-core";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function open(
  path: string,
  scenario: MockScenario = "editor",
  change: (state: ReturnType<typeof createState>) => void = () => {},
) {
  const state = createState(scenario);
  change(state);
  server.use(...createHandlers(state));
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return router;
}

/**
 * The rules that jsdom can decide: structure, names, roles and landmarks.
 * Colors and sizes need a layout engine; they are checked in a browser, see
 * the accessibility notes of the panel.
 */
async function violations() {
  const result = await axe.run(document.body, {
    runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag22aa"] },
    rules: { "color-contrast": { enabled: false } },
  });
  return result.violations.map((violation) => ({
    rule: violation.id,
    nodes: violation.nodes.map((node) => node.target.join(" ")),
  }));
}

const screens = [
  ["the API list", "/apis", "APIs"],
  ["an API overview", "/apis/orders", "orders"],
  ["an API in error", "/apis/payments", "payments"],
  ["the configuration", "/apis/orders?tab=configuration", "orders"],
  ["the YAML", "/apis/orders?tab=advanced", "orders"],
  ["a test request", "/apis/orders?tab=test", "orders"],
  ["the traffic", "/apis/orders?tab=traffic", "orders"],
  ["the Consumer list", "/consumers", "Consumers"],
  ["a Consumer", "/consumers/web-shop", "web-shop"],
  ["the History", "/history", "History"],
  ["the Release notes", "/releases", "Release notes"],
  ["an unknown address", "/nothing/here", "Page not found"],
] as const;

/** Menta has a dark and a light mode: every screen is checked in both. */
describe.each(["dark", "light"] as const)(
  "accessibility in the %s theme",
  (mode) => {
    beforeEach(() => {
      window.localStorage.setItem("varco-theme", mode);
    });

    it.each(screens)("%s has no automatic violations", async (_, path, h1) => {
      open(path);
      await screen.findByRole("heading", { level: 1, name: h1 });
      // Whatever the page reads after its title has to be there as well.
      await waitFor(() =>
        expect(screen.queryByText(/^Loading/)).not.toBeInTheDocument(),
      );
      expect(document.documentElement.dataset.theme).toBe(
        mode === "dark" ? "menta" : "menta-light",
      );
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the list with several policies of others", async () => {
      open("/apis", "editor", (state) => {
        const weather = state.apis.find((api) => api.name === "weather")!;
        weather.status = "error";
        weather.reason = { code: "foreignPolicy", message: "Open policy." };
      });
      await screen.findByRole("region", { name: "List of APIs" });
      await screen.findByText("Counted by each proxy replica");
      expect(screen.getAllByRole("listitem").length).toBeGreaterThan(1);
      expect(await violations()).toEqual([]);
    });

    it.each([
      ["waiting for the Gateway", "/apis/moving-prepare", "in progress"],
      ["being verified", "/apis/moving-verify", "in progress"],
      ["failed", "/apis/moving-failed", "failed"],
      [
        "in Configuration",
        "/apis/moving-prepare?tab=configuration",
        "in progress",
      ],
    ])(
      "has no automatic violations in an address change %s",
      async (_, path, what) => {
        open(path, "address-change");
        await screen.findByRole("heading", {
          name: `Address change ${what}`,
        });
        await screen.findByRole("link", { name: /Edit|Close/ });
        expect(await violations()).toEqual([]);
      },
    );

    it("has no automatic violations in an API with a person who can only read", async () => {
      open("/apis/orders", "read-only");
      await screen.findByRole("group", { name: "Actions" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the empty list", async () => {
      open("/apis", "editor", (state) => {
        state.apis = [];
      });
      await screen.findByRole("heading", { name: "No APIs yet." });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the list for a person who can only look", async () => {
      open("/apis", "read-only");
      await screen.findByRole("region", { name: "List of APIs" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the list that could not be read", async () => {
      server.use(
        http.get("/api/v1/apis", () =>
          HttpResponse.json(
            { status: 501, code: "internal", title: "Not implemented." },
            {
              status: 501,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
        ...createHandlers(createState()),
      );
      const router = createMemoryRouter(routes, { initialEntries: ["/apis"] });
      render(<App router={router} />);
      await screen.findByText("The APIs could not be read.");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations with a dialog open", async () => {
      open("/apis/orders?tab=access");
      await userEvent.click(
        await screen.findByRole("button", { name: "Add key" }),
      );
      await screen.findByRole("dialog", { name: "Add key" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in a Consumer with Keys in every state", async () => {
      open("/consumers/partner-acme", "key-states");
      await screen.findByRole("list", { name: "Keys of partner-acme" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the empty Consumer list", async () => {
      open("/consumers", "editor", (state) => {
        state.consumers.length = 0;
        state.apis.forEach((api) => (api.access = []));
      });
      await screen.findByRole("heading", { name: "No Consumers yet." });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations when the Consumer list is read only", async () => {
      open("/consumers", "read-only");
      await screen.findByRole("link", { name: /^web-shop orders/ });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations with the Key shown once", async () => {
      open("/consumers/back-office");
      const user = userEvent.setup();
      await user.click(
        await screen.findByRole("button", { name: "Create Key" }),
      );
      await user.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: "Create key",
        }),
      );
      await screen.findByLabelText("Key value");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations with owners and limits, and in their dialog", async () => {
      open("/consumers/web-shop", "editor", (state) => {
        state.consumers[0]!.owner = "oidc:dana@example.com";
        state.consumers[0]!.maxKeys = 1;
      });
      await screen.findByText("Limit reached: 1 of 1 Keys.");
      expect(await violations()).toEqual([]);
      const user = userEvent.setup();
      await user.click(
        screen.getByRole("button", {
          name: "Edit owner and Key limit of web-shop",
        }),
      );
      const form = within(await screen.findByRole("dialog"));
      await user.type(form.getByLabelText("Key limit"), "x");
      await user.click(form.getByRole("button", { name: "Save" }));
      await form.findByRole("alert");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations on the page of a Consumer with an owner", async () => {
      open("/consumers/web-shop", "editor", (state) => {
        state.consumers[0]!.owner = "oidc:dana@example.com";
      });
      await screen.findByText(/Owned by oidc:dana@example.com/);
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations with the dialogs of the Consumer screens", async () => {
      open("/consumers/partner-acme", "key-states");
      const user = userEvent.setup();
      for (const name of [
        "New Consumer",
        "Create Key",
        "Revoke key vk_3pQx of partner-acme",
      ]) {
        await user.click(await screen.findByRole("button", { name }));
        await screen.findByRole("dialog");
        expect(await violations()).toEqual([]);
        await user.keyboard("{Escape}");
        await waitFor(() =>
          expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
        );
      }
    });

    it("has no automatic violations when the person can only look", async () => {
      open("/apis/orders?tab=access", "read-only");
      await screen.findByRole("heading", { level: 1, name: "orders" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the catalog of a Developer", async () => {
      const router = open("/apis", "developer");
      await screen.findByRole("list", { name: "You can call" });
      expect(await violations()).toEqual([]);
      // Granted and pending, rejected, Public, and not asked for yet.
      for (const name of ["orders", "shipping", "catalog", "payments"]) {
        await act(() => router.navigate(`/apis/${name}`));
        await screen.findByRole("heading", { level: 1, name });
        expect(await violations()).toEqual([]);
      }
    });

    it("has no automatic violations in the catalog with an API that takes no request", async () => {
      open("/apis/legacy", "developer", (state) => {
        const legacy = state.apis.find(({ name }) => name === "legacy")!;
        legacy.deployedSpec = {
          ...(legacy.deployedSpec ?? legacy.draft),
          protection: "protected",
        };
      });
      await screen.findByText(/being retired/);
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the empty and filtered catalog", async () => {
      open("/apis?q=nothing-like-this", "developer");
      await screen.findByText(/^No API matches/);
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the empty catalog", async () => {
      open("/apis", "developer", (state) => {
        state.visibleApis = ["no-such-api"];
      });
      await screen.findByRole("heading", { name: "No APIs to show yet." });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the catalog that could not be read", async () => {
      server.use(
        http.get("/api/v1/catalog", () =>
          HttpResponse.json(
            { status: 503, code: "clusterUnavailable", title: "No cluster." },
            {
              status: 503,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
        ...createHandlers(createState("developer")),
      );
      const router = createMemoryRouter(routes, { initialEntries: ["/apis"] });
      render(<App router={router} />);
      await screen.findByText("The APIs could not be read.");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in My applications, with its Keys open", async () => {
      const router = open("/applications", "developer");
      await screen.findByRole("list", { name: "Rejected" });
      expect(await violations()).toEqual([]);
      for (const name of ["checkout-web", "mobile-app", "partner-sync"]) {
        await act(() => router.navigate(`/applications/${name}`));
        await screen.findByRole("heading", { level: 1, name });
        expect(await violations()).toEqual([]);
      }
    });

    it("has no automatic violations in My applications when it is empty", async () => {
      open("/applications", "developer", (state) => {
        state.consumers = state.consumers.filter(
          ({ owner }) => owner !== state.me.user,
        );
        state.requests = [];
      });
      await screen.findByRole("heading", { name: "No applications yet." });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in My applications that could not be read", async () => {
      server.use(
        http.get("/api/v1/me/applications", () =>
          HttpResponse.json(
            { status: 503, code: "clusterUnavailable", title: "No cluster." },
            {
              status: 503,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
        ...createHandlers(createState("developer")),
      );
      const router = createMemoryRouter(routes, {
        initialEntries: ["/applications"],
      });
      render(<App router={router} />);
      await screen.findByText("The applications could not be read.");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in My applications with its dialogs and the Key shown once", async () => {
      open("/applications/checkout-web", "developer");
      const user = userEvent.setup();
      for (const name of [
        "Revoke key vk_8f3aQ of checkout-web",
        "Withdraw request of checkout-web for orders",
      ]) {
        await user.click(await screen.findByRole("button", { name }));
        await screen.findByRole("dialog");
        expect(await violations()).toEqual([]);
        await user.keyboard("{Escape}");
        await waitFor(() =>
          expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
        );
      }
      await user.click(
        screen.getByRole("button", { name: "Create Key for checkout-web" }),
      );
      await user.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: "Create key",
        }),
      );
      await screen.findByLabelText("Key value");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the requests of an approver", async () => {
      open("/requests", "approver", (state) => {
        // The oldest is the one that is shown: with a previous outcome.
        state.requests = state.requests.filter(
          ({ application, state }) =>
            application !== "billing-portal" || state !== "pending",
        );
      });
      await screen.findByText(/you cannot decide/);
      await screen.findByText("Asked before:");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the requests, decided and applying", async () => {
      const state = createState("approver");
      const stuck = state.requests.find(
        ({ application }) => application === "ops-dashboard",
      )!;
      stuck.statusReason = {
        code: "nameInUse",
        message: "The application name is taken.",
      };
      server.use(...createHandlers(state, { settleAfter: 60_000 }));
      const router = createMemoryRouter(routes, {
        initialEntries: [`/requests/${stuck.id}`],
      });
      render(<App router={router} />);
      const user = userEvent.setup();
      await screen.findByText("The application name is taken.");
      await user.click(
        screen.getByRole("button", { name: /^Show \d+ answer/ }),
      );
      expect(await violations()).toEqual([]);
      // An answered one, then one whose answer is being applied.
      await user.click(
        screen.getByRole("link", { name: /^partner-sync .* for shipping/ }),
      );
      await screen.findByText(/^“Shipping is internal/);
      expect(await violations()).toEqual([]);
      await user.click(screen.getByRole("link", { name: /^stock-sync/ }));
      await user.click(
        await screen.findByRole("button", { name: /^Approve stock-sync/ }),
      );
      await user.click(
        within(await screen.findByRole("dialog")).getByRole("button", {
          name: "Approve",
        }),
      );
      await screen.findByText("Applying approval…");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the decision window, empty and with an error", async () => {
      open("/requests", "approver");
      const user = userEvent.setup();
      await user.click(
        await screen.findByRole("link", { name: /^stock-sync/ }),
      );
      await user.click(
        await screen.findByRole("button", { name: /^Reject stock-sync/ }),
      );
      const dialog = await screen.findByRole("dialog", {
        name: /^Reject stock-sync/,
      });
      expect(await violations()).toEqual([]);
      server.use(
        http.post("/api/v1/requests/:id/reject", () =>
          HttpResponse.json(
            {
              status: 409,
              code: "alreadyDecided",
              title: "This request has already been decided.",
            },
            {
              status: 409,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
      );
      await user.click(within(dialog).getByRole("button", { name: "Reject" }));
      await within(dialog).findByRole("alert");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the empty and filtered requests", async () => {
      open("/requests?q=nothing-like-this", "approver");
      await screen.findByText(/^No request matches/);
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations when there are no requests", async () => {
      open("/requests", "approver", (state) => {
        state.requests = [];
      });
      await screen.findByRole("heading", { name: "No requests yet." });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the requests that could not be read", async () => {
      server.use(
        http.get("/api/v1/requests", () =>
          HttpResponse.json(
            { status: 503, code: "clusterUnavailable", title: "No cluster." },
            {
              status: 503,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
        ...createHandlers(createState("approver")),
      );
      const router = createMemoryRouter(routes, {
        initialEntries: ["/requests"],
      });
      render(<App router={router} />);
      await screen.findByText("The requests could not be read.");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the form that asks for access, with errors and once sent", async () => {
      open("/apis/inventory", "developer");
      const user = userEvent.setup();
      const form = within(
        await screen.findByRole("form", {
          name: "Ask for access to inventory",
        }),
      );
      const name = form.getByLabelText("Application name");
      // A name that is not valid, then one that is in use, then a free one.
      await user.type(name, "Bad_");
      await form.findByRole("alert");
      expect(await violations()).toEqual([]);
      await user.clear(name);
      await user.type(name, "billing-portal{Enter}");
      await form.findByText(/already in use/);
      expect(await violations()).toEqual([]);
      await user.clear(name);
      await user.type(name, "stock-board{Enter}");
      await screen.findByRole("status", { name: "Request sent" });
      expect(await violations()).toEqual([]);
    });
  },
);

describe("accessibility", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("has one main landmark with a skip link that moves focus to it", async () => {
    open("/apis");
    await screen.findByRole("heading", { level: 1, name: "APIs" });
    expect(screen.getAllByRole("main")).toHaveLength(1);
    const user = userEvent.setup();
    await user.tab();
    const skip = screen.getByRole("link", { name: "Skip to content" });
    expect(skip).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("main")).toHaveFocus();
  });

  it("moves focus to the new page after a navigation, not when the settings open", async () => {
    open("/apis/orders");
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 1, name: "orders" });
    await user.click(await screen.findByRole("link", { name: "Edit" }));
    await screen.findByRole("form", { name: "Edit orders" });
    expect(screen.getByRole("heading", { level: 1 })).not.toHaveFocus();
    await user.click(screen.getByRole("link", { name: "Consumers" }));
    const title = await screen.findByRole("heading", {
      level: 1,
      name: "Consumers",
    });
    await waitFor(() => expect(title).toHaveFocus());
  });

  it("tells that the one-time key window does not close with Escape", async () => {
    open("/apis/orders?tab=access");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add key" }));
    await user.type(await screen.findByRole("textbox"), "fresh{Enter}");
    expect(
      await screen.findByText(/Escape and a click outside do not close/),
    ).toBeInTheDocument();
  });
});

/** The screens and dialogs outside the three of the design, in both modes. */
describe.each(["dark", "light"] as const)(
  "accessibility of the other screens in the %s theme",
  (mode) => {
    beforeEach(() => {
      window.localStorage.setItem("varco-theme", mode);
    });

    it("has no automatic violations on the No access screen", async () => {
      open("/apis", "no-access");
      await screen.findByRole("heading", { level: 1, name: "No access" });
      expect(screen.getByLabelText("Your identity")).toBeInTheDocument();
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations on the Signed out screen", async () => {
      open("/signed-out", "signed-out");
      await screen.findByRole("heading", { level: 1, name: "Signed out" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations on the screen for an unreachable Varco", async () => {
      open("/apis", "unreachable");
      await screen.findByRole(
        "heading",
        { level: 1, name: "Varco is not available" },
        { timeout: 6000 },
      );
      expect(await violations()).toEqual([]);
    }, 10_000);

    it("has no automatic violations in the empty and filtered History", async () => {
      open("/history", "editor", (state) => {
        state.history = [];
      });
      await screen.findByRole("heading", { name: "Nothing recorded yet" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the History that could not be read", async () => {
      server.use(
        http.get("/api/v1/history", () =>
          HttpResponse.json(
            { status: 501, code: "internal", title: "Not implemented." },
            {
              status: 501,
              headers: { "Content-Type": "application/problem+json" },
            },
          ),
        ),
      );
      const state = createState();
      server.use(
        ...createHandlers(state).filter(
          (handler) => !String(handler.info.path).includes("/history"),
        ),
      );
      const router = createMemoryRouter(routes, {
        initialEntries: ["/history"],
      });
      render(<App router={router} />);
      await screen.findByRole("heading", {
        name: "The history could not be read",
      });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations with the dialogs of the API screens", async () => {
      open("/apis");
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "New API" }));
      await screen.findByRole("dialog", { name: "New API" });
      // The refusal of a name is shown inside the dialog.
      await user.type(screen.getByLabelText("Name"), "Bad Name{Enter}");
      await screen.findByRole("alert");
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the grant and delete dialogs", async () => {
      open("/apis/orders?tab=access");
      const user = userEvent.setup();
      await user.click(
        await screen.findByRole("button", { name: "Grant access" }),
      );
      await screen.findByRole("dialog", { name: "Grant access" });
      await waitFor(() =>
        expect(screen.queryByText("Loading…")).not.toBeInTheDocument(),
      );
      expect(await violations()).toEqual([]);
      await user.keyboard("{Escape}");
      await waitFor(() =>
        expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
      );

      await user.click(
        await screen.findByRole("button", { name: "Delete API" }),
      );
      await screen.findByRole("dialog", { name: "Delete orders?" });
      expect(await violations()).toEqual([]);
    });

    it("has no automatic violations in the confirmation of a Consumer delete", async () => {
      open("/consumers/back-office");
      const user = userEvent.setup();
      await user.click(
        await screen.findByRole("button", { name: /^Delete the Consumer/ }),
      );
      await screen.findByRole("dialog");
      expect(await violations()).toEqual([]);
    });
  },
);
