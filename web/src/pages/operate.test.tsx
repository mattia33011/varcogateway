// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { QueryClient } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Schemas } from "@/api/client";
import { App } from "@/app";
import { handedKey } from "@/apis/handed-key";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

// The client that the app creates, to look into its caches.
let client: QueryClient;
vi.mock("@/api/query-client", async (original) => {
  const module = await original<typeof import("@/api/query-client")>();
  return {
    ...module,
    createQueryClient: (...args: Parameters<typeof module.createQueryClient>) =>
      (client = module.createQueryClient(...args)),
  };
});
afterEach(() => vi.restoreAllMocks());

function mock(scenario: MockScenario = "editor") {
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
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const dialog = async () => within(await screen.findByRole("dialog"));

describe("what to look at although it works", () => {
  it("says once per host that a certificate ends, over the list, and marks a Backend that is down", async () => {
    mock("warnings");
    open("/apis");
    const notices = await screen.findByRole("region", {
      name: "Certificates about to expire",
    });
    expect(notices.querySelectorAll("p")).toHaveLength(1);
    expect(notices).toHaveTextContent(
      /The certificate of api\.example\.com expires on .*, in 1[12] days\. \d APIs use it\./,
    );
    expect(
      screen.getByRole("link", { name: /orders.*No ready endpoints/ }),
    ).toHaveTextContent("Ready");
    expect(screen.getAllByText("No ready endpoints")).toHaveLength(1);
  });

  it("explains both on the page of the API, with what to run", async () => {
    mock("warnings");
    open("/apis/orders");
    const down = await screen.findByLabelText("No ready endpoints");
    expect(down).toHaveTextContent(
      /The Service orders has had no ready endpoints since .*Callers are probably getting errors\. Check its pods\./,
    );
    expect(down).toHaveTextContent(
      "kubectl -n shop get endpointslices -l kubernetes.io/service-name=orders",
    );
    const certificate = screen.getByLabelText("The certificate expires soon");
    expect(certificate).toHaveTextContent("Renew the Secret api-example-com");
    expect(certificate).toHaveTextContent(
      "kubectl -n varco get secret api-example-com -o jsonpath='{.data.tls\\.crt}'",
    );
  });

  it("tells when an old certificate was last seen, and when it is not that of the host", async () => {
    const state = mock("warnings");
    Object.assign(find(state, "orders").certificateExpiring!, {
      intermediate: true,
      lastCheckedAt: "2026-01-02T14:02:00Z",
    });
    open("/apis/orders");
    expect(
      await screen.findByLabelText("The certificate expires soon"),
    ).toHaveTextContent(
      /An intermediate certificate served for api\.example\.com .*last checked at Jan 2, 2026/,
    );
  });

  it("tells that Keys may have travelled in clear, and what to do", async () => {
    const state = mock("warnings");
    find(state, "orders").keyEncryption = {
      problem: "policyWasMissing",
      message: "The BackendTLSPolicy varco-verifier was missing.",
    };
    open("/apis/orders");
    expect(
      await screen.findByLabelText("Some Keys may have travelled in clear"),
    ).toHaveTextContent(
      "The BackendTLSPolicy varco-verifier was missing. If others can read the traffic of the cluster, replace the Keys in use.",
    );
  });

  it("tells it before a deploy, without holding it back", async () => {
    const state = mock("warnings");
    const draft = find(state, "payments");
    draft.draft.backend = find(state, "orders").draft.backend!;
    draft.status = "ready";
    delete draft.reason;
    delete draft.certificateExpiring;
    open("/apis/payments");
    const notes = await screen.findByLabelText("Before you deploy");
    expect(notes).toHaveTextContent(
      "The Service orders has no ready endpoints now. You can deploy all the same",
    );
    expect(notes).toHaveTextContent("The certificate of api.example.com");
    expect(button("Deploy changes")).toBeEnabled();
  });
});

describe("duplicating an API", () => {
  it("creates a Protected draft without the path prefix, and opens its settings", async () => {
    const state = mock();
    const { router } = open("/apis/catalog");
    await userEvent.click(
      await screen.findByRole("button", { name: "Duplicate" }),
    );
    const asked = await dialog();
    expect(asked.getByText(/Accesses are not copied/)).toBeVisible();
    expect(asked.getByLabelText("Name")).toHaveValue("");
    await userEvent.type(asked.getByLabelText("Name"), "catalog-v2");
    await userEvent.click(asked.getByRole("button", { name: "Create draft" }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis/catalog-v2"),
    );
    expect(
      await screen.findByText(
        /The original is Public\. This copy is Protected/,
      ),
    ).toBeVisible();
    expect(screen.getByLabelText("Path prefix")).toHaveValue("");
    expect(screen.getByLabelText("Host")).toHaveValue("api.example.com");
    expect(find(state, "catalog-v2").draft.protection).toBe("protected");
    expect(state.history[0]).toMatchObject({
      action: "api.duplicate",
      resourceName: "catalog-v2",
      relatedName: "catalog",
    });
  });

  it("refuses a name that is taken", async () => {
    mock();
    open("/apis/orders");
    await userEvent.click(
      await screen.findByRole("button", { name: "Duplicate" }),
    );
    const asked = await dialog();
    await userEvent.type(asked.getByLabelText("Name"), "catalog");
    await userEvent.click(asked.getByRole("button", { name: "Create draft" }));
    expect(await asked.findByRole("alert")).toHaveTextContent(
      "An API with this name already exists.",
    );
  });

  it("waits for edits to be saved", async () => {
    mock();
    open("/apis/orders?tab=configuration");
    await userEvent.type(await screen.findByLabelText("Path prefix"), "x");
    await userEvent.click(screen.getByRole("link", { name: "Close" }));
    expectUnavailable(
      await screen.findByRole("button", { name: "Duplicate" }),
      "Save or undo your edits first.",
    );
  });
});

describe("a test request", () => {
  const send = () => userEvent.click(button("Send"));

  it("shows how the Gateway refuses a call without a Key", async () => {
    const state = mock();
    open("/apis/orders?tab=test");
    expect(
      await screen.findByText(/This does not check your DNS/),
    ).toBeVisible();
    await send();
    expect(await screen.findByText("The Gateway refused this.")).toBeVisible();
    expect(screen.getByText("Status 401")).toBeVisible();
    expect(state.history[0]).toMatchObject({
      action: "api.test",
      method: "GET",
      status: 401,
    });
  });

  it("sends what was typed, shows the answer, and keeps the Key nowhere else", async () => {
    mock();
    const bodies: Schemas["TestRequest"][] = [];
    server.events.on("request:start", ({ request }) => {
      if (request.url.endsWith("/test-request")) {
        void request
          .clone()
          .json()
          .then((sent) => bodies.push(sent as Schemas["TestRequest"]));
      }
    });
    open("/apis/orders?tab=test");
    const key = await screen.findByLabelText("Key (optional)");
    expect(key).toHaveAttribute("type", "password");
    expect(screen.queryByText(/real Backend/)).not.toBeInTheDocument();
    await userEvent.selectOptions(screen.getByLabelText("Method"), "POST");
    expect(screen.getByText(/This reaches the real Backend/)).toBeVisible();
    await userEvent.type(key, "vk_PLANTED");
    await userEvent.type(screen.getByLabelText("Path"), "/items");
    await userEvent.type(screen.getByLabelText("Query (optional)"), "?page=2");
    await userEvent.click(button("Add header"));
    await userEvent.type(screen.getByLabelText("Name of header 1"), "X-A");
    await userEvent.type(screen.getByLabelText("Value of header 1"), "b");
    await userEvent.type(screen.getByLabelText("Body (optional)"), "hello");
    await send();
    expect(await screen.findByText("Status 200")).toBeVisible();
    expect(bodies).toEqual([
      {
        method: "POST",
        path: "/items",
        query: "page=2",
        headers: [{ name: "X-A", value: "b" }],
        body: "hello",
        key: "vk_PLANTED",
      },
    ]);
    expect(screen.getByLabelText("Body of the answer").textContent).toBe(
      '{\n  "items": [\n    {\n      "id": 1,\n      "total": 12.5\n    }\n  ]\n}',
    );
    expect(
      screen.getByText(/According to the configuration/),
    ).toHaveTextContent("the Backend receives /orders/items");
    // It stays for the next one, and is in no cache, storage or address.
    expect(key).toHaveValue("vk_PLANTED");
    const caches = JSON.stringify([
      client
        .getQueryCache()
        .getAll()
        .map(({ state }) => state),
      client
        .getMutationCache()
        .getAll()
        .map(({ state }) => state),
      { ...window.localStorage },
      { ...window.sessionStorage },
    ]);
    expect(caches).not.toContain("PLANTED");
  });

  it("puts a refusal next to the header or the path it is about", async () => {
    mock();
    open("/apis/orders?tab=test");
    await screen.findByLabelText("Path");
    await userEvent.click(button("Add header"));
    await userEvent.click(button("Add header"));
    // The first row is empty and is not sent: the second is the first header.
    await userEvent.type(screen.getByLabelText("Name of header 2"), "Host");
    await send();
    expect(await screen.findByText(/Is set by Varco/)).toBeVisible();
    expect(screen.getByLabelText("Name of header 2")).toBeInvalid();
    expect(screen.getByLabelText("Name of header 1")).toBeValid();
    await userEvent.click(button("Remove header 2"));
    await userEvent.type(screen.getByLabelText("Path"), "/../x");
    await send();
    expect(await screen.findByText(/leave the path of the API/)).toBeVisible();
  });

  it("says why nothing answered, and what is not text", async () => {
    mock();
    const answers: Partial<Schemas["TestResult"]>[] = [
      { failure: { kind: "certificate", message: "It has expired." } },
      { status: 200, contentType: "image/png", bodySize: 512 },
      { status: 401, answeredBy: "other", body: "x", bodyCut: true },
      {
        status: 302,
        headers: [{ name: "Location", value: "https://elsewhere.example" }],
      },
    ];
    server.use(
      http.post("/api/v1/apis/orders/test-request", () =>
        HttpResponse.json({
          url: "https://api.example.com/orders",
          durationMs: 3,
          headers: [],
          ...answers.shift(),
        }),
      ),
    );
    open("/apis/orders?tab=test");
    await screen.findByLabelText("Path");
    await send();
    expect(
      await screen.findByLabelText(/Nothing was sent: the certificate/),
    ).toHaveTextContent("It has expired.");
    await send();
    expect(
      await screen.findByText(/image\/png, 512 bytes: not text/),
    ).toBeVisible();
    await send();
    expect(
      await screen.findByText(/did not come from the Gateway's own check/),
    ).toBeVisible();
    expect(screen.getByText(/^Cut here/)).toBeVisible();
    await send();
    expect(await screen.findByText(/shown, not followed/)).toBeVisible();
  });

  it("offers the previous address during a change, and notes what is not deployed", async () => {
    mock("address-change");
    open("/apis/moving-verify?tab=test");
    await userEvent.selectOptions(
      await screen.findByLabelText("Address"),
      "previous",
    );
    await send();
    expect(
      await screen.findByText("https://api.example.com/moving-verify"),
    ).toBeVisible();
  });

  it("asks for a deploy first, and takes no Key for a Public API", async () => {
    mock();
    const first = open("/apis/reports?tab=test");
    expect(await screen.findByText("Deploy the API first")).toBeVisible();
    first.unmount();
    open("/apis/catalog?tab=test");
    await screen.findByLabelText("Path");
    expect(screen.queryByLabelText("Key (optional)")).not.toBeInTheDocument();
  });

  it("is not for who can only read", async () => {
    mock("read-only");
    open("/apis/orders?tab=test");
    await screen.findByLabelText("Path");
    expectUnavailable(button("Send"));
  });

  it("gets a new Key in memory from the window that shows it once", async () => {
    mock();
    const { router } = open("/consumers/back-office");
    await userEvent.click(
      await screen.findByRole("button", { name: "Create Key" }),
    );
    const asked = await dialog();
    await userEvent.click(asked.getByRole("button", { name: "Create key" }));
    const value = (await asked.findByLabelText("Key value")).textContent;
    await userEvent.click(await asked.findByRole("button", { name: "Try it" }));
    expect(await screen.findByLabelText("Key (optional)")).toHaveValue(value);
    expect(router.state.location.pathname).toBe("/apis/orders");
    expect(JSON.stringify(router.state.location)).not.toContain(value);
    expect(handedKey("orders")).toBe("");
  });
});

describe("the calls of an API", () => {
  const calls = async () =>
    within(await screen.findByRole("region", { name: "Calls" }));

  it("records only when asked, and shows what was sent and answered", async () => {
    const state = mock();
    open("/apis/orders?tab=traffic");
    const region = await calls();
    await userEvent.click(
      await region.findByRole("button", { name: "Record calls" }),
    );
    const list = within(await region.findByRole("list", { name: "Calls" }));
    expect(state.history[0]).toMatchObject({ action: "api.startRecording" });
    expect(region.getByText(/It stops by itself at/)).toBeInTheDocument();

    await userEvent.click(
      list.getByRole("button", { name: /201.*POST.*token=hidden/ }),
    );
    expect(await region.findByLabelText("Request, headers")).toHaveTextContent(
      "authorization: hidden by Varco",
    );
    expect(region.getByLabelText("Request, body")).toHaveTextContent(
      '"quantity": 2',
    );
    expect(
      region.getByText("image/png, 2,048 bytes: not text, so it is not shown."),
    ).toBeInTheDocument();

    await userEvent.click(list.getByRole("button", { name: /401.*GET/ }));
    expect(
      await region.findByText(/The Gateway says: api key authentication/),
    ).toBeInTheDocument();
    expect(region.getAllByRole("button", { expanded: true })).toHaveLength(1);

    await userEvent.click(region.getByRole("button", { name: "Stop" }));
    expect(
      await region.findByRole("button", { name: "Record again" }),
    ).toBeInTheDocument();
    expect(list.getAllByRole("listitem")).toHaveLength(2);
  });

  it("says why a recording did not start", async () => {
    mock();
    server.use(
      http.post("/api/v1/apis/orders/recording", () =>
        HttpResponse.json(
          {
            title: "Conflict",
            status: 409,
            code: "recordingRefused",
            detail: "The policy infra/logs already configures the access log.",
          },
          {
            status: 409,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    open("/apis/orders?tab=traffic");
    const region = await calls();
    await userEvent.click(
      await region.findByRole("button", { name: "Record calls" }),
    );
    expect(await region.findByRole("alert")).toHaveTextContent(
      "The policy infra/logs already configures the access log.",
    );
  });

  it("tells of what can go wrong, before and after", async () => {
    const state = mock();
    state.recordingCanStall = true;
    open("/apis/orders?tab=traffic");
    const region = await calls();
    const start = await region.findByRole("button", { name: "Record calls" });
    expect(region.getByText(/large answer can stall/)).toBeInTheDocument();
    await userEvent.click(start);
    await region.findByRole("list", { name: "Calls" });
    expect(
      region.queryByText(/large answer can stall/),
    ).not.toBeInTheDocument();
    state.recordings.orders!.endedBecause = "notEncrypted";
    state.recordings.orders!.calls[1]!.request = {
      unseen: true,
      headers: [],
      bodySize: 0,
      bodyCut: false,
    };
    await userEvent.click(region.getByRole("button", { name: "Stop" }));
    expect(
      await region.findByText("The recording ended before its time"),
    ).toBeInTheDocument();
    await userEvent.click(region.getByRole("button", { name: /401.*GET/ }));
    expect(
      await region.findByText(/refused the call before it copied/),
    ).toBeInTheDocument();
  });

  it("says that the recorder does not answer", async () => {
    mock();
    server.use(
      http.get("/api/v1/apis/orders/recording", () =>
        HttpResponse.json({ state: "unavailable", total: 0, calls: [] }),
      ),
    );
    open("/apis/orders?tab=traffic");
    expect(
      await (await calls()).findByText("The recorder does not answer"),
    ).toBeInTheDocument();
  });

  it("says that it is off, and how to turn it on", async () => {
    mock().recordingEnabled = false;
    open("/apis/orders?tab=traffic");
    expect(
      await (await calls()).findByText("recording.enabled"),
    ).toBeInTheDocument();
  });

  it("is not there for who can only read", async () => {
    mock("read-only");
    open("/apis/orders?tab=traffic");
    await screen.findByLabelText("Figures");
    expect(
      screen.queryByRole("region", { name: "Calls" }),
    ).not.toBeInTheDocument();
  });
});

describe("the traffic of an API", () => {
  it("shows the figures of the last day, and of another period", async () => {
    mock();
    open("/apis/orders");
    await userEvent.click(await screen.findByRole("link", { name: "Traffic" }));
    const figures = await screen.findByLabelText("Figures");
    expect(figures).toHaveTextContent("No valid Key (401): 2,880");
    expect(figures).toHaveTextContent("Rate limit (429): 14");
    expect(figures).toHaveTextContent("own check adds about two a minute");
    expect(figures).toHaveTextContent("42 ms");
    expect(button("24 hours")).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText("Requests every 30 minutes")).toBeVisible();
    await userEvent.click(button("7 days"));
    expect(await screen.findByText("Requests every 3 hours")).toBeVisible();
  });

  it("reads the steps with the keyboard, and in a table", async () => {
    mock();
    open("/apis/orders?tab=traffic");
    const chart = await screen.findByRole("slider", {
      name: "Requests in time",
    });
    chart.focus();
    const last = chart.getAttribute("aria-valuetext");
    expect(last).toMatch(/requests, 0 errors of the Backend$/);
    await userEvent.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(chart).toHaveAttribute("aria-valuenow", "46");
    await userEvent.keyboard("{Home}{ArrowLeft}");
    expect(chart).toHaveAttribute("aria-valuenow", "1");
    expect(screen.getAllByRole("row", { hidden: true })).toHaveLength(49);
  });

  it.each([
    ["noRequests", "No requests seen in this period"],
    ["noMetrics", "Prometheus has no metrics of this Gateway"],
    ["unreachable", "Prometheus did not answer"],
    ["notConfigured", "No Prometheus is connected"],
    ["unsupported", "No metrics for this Gateway"],
  ] as const)("says %s in words, without a figure", async (state, words) => {
    mock().traffic = state;
    open("/apis/orders?tab=traffic");
    expect(await screen.findByText(words)).toBeVisible();
    expect(screen.queryByLabelText("Figures")).not.toBeInTheDocument();
  });

  it("does not call a latency that is not known zero", async () => {
    mock();
    server.use(
      http.get("/api/v1/apis/orders/traffic", () =>
        HttpResponse.json({
          state: "ok",
          period: "24h",
          figures: {
            requests: 0,
            backendErrors: 0,
            refusedNoKey: 12,
            refusedRateLimit: 0,
          },
          points: [],
        }),
      ),
    );
    open("/apis/orders?tab=traffic");
    expect(await screen.findByText("Not known")).toBeVisible();
  });
});

describe("the traffic on a Gateway that does not tell everything", () => {
  const answer = (more: object, figures: object) =>
    server.use(
      http.get("/api/v1/apis/orders/traffic", () =>
        HttpResponse.json({
          state: "ok",
          period: "24h",
          figures: { requests: 40, backendErrors: 2, ...figures },
          points: [],
          ...more,
        }),
      ),
    );

  it("gives the reason in place of the number", async () => {
    mock();
    const missing = [
      { figure: "refusedRateLimit", message: "It counts them all together." },
    ];
    answer({ missing }, { refusedNoKey: 12 });
    open("/apis/orders?tab=traffic");
    const figures = await screen.findByLabelText("Figures");
    expect(figures).toHaveTextContent("12 or more");
    expect(figures).toHaveTextContent("Rate limit (429): not known");
    expect(figures).toHaveTextContent("It counts them all together.");
    expect(figures).not.toHaveTextContent("Rate limit (429): 0");
  });

  it("does not say zero when what it knows is zero", async () => {
    mock();
    const missing = [
      { figure: "refusedRateLimit", message: "It counts them all together." },
      { figure: "latency", message: "It has no such time." },
    ];
    answer({ missing }, { refusedNoKey: 0 });
    open("/apis/orders?tab=traffic");
    const figures = await screen.findByLabelText("Figures");
    expect(within(figures).getAllByText("Not known")).toHaveLength(2);
    expect(figures).toHaveTextContent("It has no such time.");
    expect(figures).not.toHaveTextContent("The Backend answered nothing.");
  });

  it.each(["ok", "noRequests"])(
    "says that nothing is counted while the Backend is down (%s)",
    async (state) => {
      mock();
      answer(
        { state, backendDownUncounted: true },
        { refusedNoKey: 0, refusedRateLimit: 0 },
      );
      open("/apis/orders?tab=traffic");
      expect(
        await screen.findByText("Some requests are not counted now"),
      ).toBeVisible();
    },
  );
});

describe("the life of a Key", () => {
  const keys = async () =>
    within(await screen.findByRole("list", { name: "Keys of partner-acme" }));
  const row = async (prefix: string) =>
    within(
      (await keys())
        .getAllByText(`${prefix}…`)[0]!
        .closest("li") as HTMLElement,
    );

  it("tells when each ends, which was replaced and which has expired", async () => {
    mock("warnings");
    open("/consumers/partner-acme");
    expect(
      (await row("vk_Ab12")).getByText(/^Expires on .*, in [45] days$/),
    ).toBeVisible();
    expect(
      (await row("vk_Ab12")).getByText("Last used on Dec 28, 2026"),
    ).toBeVisible();
    expect(
      (await keys()).getByText("No use seen since Dec 1, 2026"),
    ).toBeVisible();
    const replaced = await row("vk_Cd34");
    expect(replaced.getByText(/^Replaced by/)).toHaveTextContent(
      /vk_Ef56… on .*, still works/,
    );
    expect(replaced.queryByRole("button", { name: /^Replace/ })).toBeNull();
    const expired = await row("vk_Gh78");
    expect(expired.getByText("Expired")).toBeVisible();
    expect(
      expired.getByRole("button", { name: /^Remove key vk_Gh78/ }),
    ).toBeVisible();
    expect(expired.queryByRole("button", { name: /expir/i })).toBeNull();
    expect(
      screen.getByRole("link", { name: /partner-acme.*a Key expires soon/ }),
    ).toBeInTheDocument();
  });

  it("replaces one with a new Key of the same life, and leaves the old one working", async () => {
    const state = mock("warnings");
    open("/consumers/partner-acme");
    await userEvent.click(
      (await row("vk_Ab12")).getByRole("button", { name: /^Replace/ }),
    );
    const asked = await dialog();
    expect(asked.getByLabelText("Expiry of the new Key")).toHaveValue("90");
    expect(asked.getByLabelText("The old Key works")).toHaveValue("");
    expect(
      asked.getByText(/Varco cannot see whether this Key is still used/),
    ).toBeVisible();
    await userEvent.click(
      asked.getByRole("button", { name: "Create the new Key" }),
    );
    expect(await asked.findByLabelText("Key value")).toBeVisible();
    expect(asked.getByText(/in the place of vk_Ab12…/)).toBeVisible();
    const consumer = state.consumers.find(
      ({ name }) => name === "partner-acme",
    )!;
    expect(consumer.keys[0]!.replacedBy).toBeDefined();
    expect(consumer.keys).toHaveLength(5);
    await userEvent.click(asked.getByRole("button", { name: "Done" }));
    expect(
      await (await row("vk_Ab12")).findByText(/^Replaced by/),
    ).toBeVisible();
    await waitFor(() =>
      expect(document.activeElement).toHaveTextContent(/vk_Ab12….*Replaced by/),
    );
  });

  it("says when the end of the old Key was not written", async () => {
    mock("warnings");
    server.use(
      http.post(
        "/api/v1/consumers/:name/keys/:id/replace",
        async ({ request }) => {
          expect(await request.json()).toHaveProperty("oldExpiresAt");
          return HttpResponse.json(
            {
              consumerName: "partner-acme",
              key: {
                id: "n",
                prefix: "vk_new00",
                createdAt: new Date().toISOString(),
                status: "waiting",
              },
              value: "vk_new00value",
              oldKeyEnd: "failed",
            },
            { status: 201 },
          );
        },
      ),
    );
    open("/consumers/partner-acme");
    await userEvent.click(
      (await row("vk_Ab12")).getByRole("button", { name: /^Replace/ }),
    );
    const asked = await dialog();
    await userEvent.selectOptions(
      asked.getByLabelText("The old Key works"),
      "1",
    );
    await userEvent.click(
      asked.getByRole("button", { name: "Create the new Key" }),
    );
    expect(
      await asked.findByText(/could not be set: both Keys work/),
    ).toBeVisible();
  });

  it("brings an expiry forward, and offers nothing later", async () => {
    const state = mock("warnings");
    open("/consumers/partner-acme");
    await userEvent.click(
      (await row("vk_Ab12")).getByRole("button", { name: /^Expire sooner/ }),
    );
    const asked = await dialog();
    const choice = asked.getByLabelText("It stops working in");
    expect(
      within(choice)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["1 day", "On a date"]);
    await userEvent.click(
      asked.getByRole("button", { name: "Set the expiry" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );
    const [key] = state.consumers.find(
      ({ name }) => name === "partner-acme",
    )!.keys;
    expect(Date.parse(key!.expiresAt!) - Date.now()).toBeLessThan(86_400_001);
  });

  it("asks for an expiry where the configuration has a maximum", async () => {
    const state = mock();
    state.me.keyMaxLifetimeDays = 60;
    open("/consumers/web-shop");
    await userEvent.click(
      await screen.findByRole("button", { name: "Create Key" }),
    );
    const asked = await dialog();
    expect(
      within(asked.getByLabelText("Expiry"))
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["30 days", "60 days", "On a date"]);
    await userEvent.selectOptions(asked.getByLabelText("Expiry"), "date");
    await userEvent.click(asked.getByRole("button", { name: "Create key" }));
    expect(await asked.findByRole("alert")).toHaveTextContent("Choose a date.");
    await userEvent.selectOptions(asked.getByLabelText("Expiry"), "60");
    await userEvent.click(asked.getByRole("button", { name: "Create key" }));
    expect(await asked.findByText(/It stops working on/)).toBeVisible();
  });

  it("warns the owner in My applications, who can replace it", async () => {
    const state = mock("developer");
    const mine = state.consumers.find(({ name }) => name === "checkout-web")!;
    mine.keys[0]!.expiresAt = new Date(
      Date.now() + 3 * 86_400_000,
    ).toISOString();
    mine.keys[0]!.expiringSoon = true;
    open("/applications");
    expect(
      await screen.findByText(/The Key vk_8f3aQ… expires on .* Replace it/),
    ).toBeVisible();
    await userEvent.click(
      screen.getAllByRole("link", { name: /checkout-web/ })[0]!,
    );
    expect(
      await screen.findByRole("button", {
        name: "Replace key vk_8f3aQ of checkout-web",
      }),
    ).not.toHaveAttribute("aria-disabled");
  });
});
