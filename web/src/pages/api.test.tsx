// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type MockInstance,
} from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { browser } from "@/session/browser";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

let replace: MockInstance<typeof browser.replace>;
let sent: { request: string; body: unknown }[];

beforeEach(() => {
  replace = vi.spyOn(browser, "replace").mockImplementation(() => {});
  sent = [];
  server.events.removeAllListeners();
  server.events.on("request:start", ({ request }) => {
    if (request.method !== "GET") {
      const entry = {
        request: `${request.method} ${new URL(request.url).pathname}`,
        body: undefined as unknown,
      };
      sent.push(entry);
      void request
        .clone()
        .json()
        .then(
          (body: unknown) => (entry.body = body),
          // A request without a body, such as the logout.
          () => {},
        );
    }
  });
});

afterEach(() => focusManager.setFocused(undefined));

function mock(scenario: MockScenario = "editor", settleAfter = 60_000) {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter }));
  return state;
}

type State = ReturnType<typeof mock>;

const find = (state: State, name: string) =>
  state.apis.find((api) => api.name === name)!;

/** Somebody else saves the draft. */
function saveElsewhere(state: State, name: string, pathPrefix: string) {
  const api = find(state, name);
  api.draft = {
    ...api.draft,
    address: { ...api.draft.address, pathPrefix },
  };
  api.draftRevision = String(Number(api.draftRevision) + 1);
}

/** As when the window gets the focus again a while later. */
function readAgain() {
  const later = Date.now() + 10_000;
  vi.spyOn(Date, "now").mockReturnValue(later);
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
}

function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return { router, ...render(<App router={router} />) };
}

const overview = (name: string) => open(`/apis/${name}`);
const configuration = (name: string) => open(`/apis/${name}?tab=configuration`);

const button = (name: string | RegExp) => screen.getByRole("button", { name });
// Sections carry labels too: only controls are fields.
const controls = { selector: "input, select" };
const field = (name: string) => screen.getByLabelText(name, controls);
const queryField = (name: string) => screen.queryByLabelText(name, controls);
const options = (name: string) =>
  within(field(name))
    .getAllByRole("option")
    .map((option) => option.textContent);
const ready = () => screen.findByRole("form", { name: /^Edit / });
/** From the API to its settings and back, as a person does. */
const edit = () => userEvent.click(screen.getByRole("link", { name: "Edit" }));
const close = () =>
  userEvent.click(screen.getByRole("link", { name: "Close" }));
/** The sentence under the name, which starts with the state. */
const says = (words: RegExp) => screen.findByText(words);
async function type(name: string, value: string) {
  await userEvent.clear(field(name));
  if (value) {
    await userEvent.type(field(name), value);
  }
}
const choose = (name: string, value: string) =>
  userEvent.selectOptions(field(name), value);
const saveButton = () => button("Save draft");
const save = () => userEvent.click(saveButton());
const unavailable = (path: string) =>
  http.get(path, () =>
    HttpResponse.json(
      { status: 503, code: "clusterUnavailable", title: "No cluster." },
      { status: 503, headers: { "Content-Type": "application/problem+json" } },
    ),
  );

describe("the path the Backend receives", () => {
  const modes = {
    keep: "Keep the path",
    remove: "Remove the prefix",
    replace: "Replace the prefix",
  };
  type Mode = keyof typeof modes;
  const choices = () =>
    within(screen.getByRole("group", { name: "Path the Backend receives" }));
  const choice = (mode: Mode) =>
    choices().getByRole("radio", { name: modes[mode] });
  const chooseMode = (mode: Mode) => userEvent.click(choice(mode));
  const rewrite = (state: State, value?: string) => {
    const api = find(state, "orders");
    for (const spec of [api.draft, api.deployedSpec!]) {
      delete spec.rewritePrefix;
      if (value) {
        spec.rewritePrefix = value;
      }
      spec.address = { ...spec.address, pathPrefix: "/meta/orders" };
    }
    return api;
  };

  it.each([
    [undefined, "keep", "Keep the path", "/meta/orders/example"],
    ["/", "remove", "Remove the prefix", "/example"],
    ["/v2", "replace", "Replace the prefix", "/v2/example"],
  ] as const)(
    "says it for %s in the page and in the form, which has nothing to save",
    async (value, option, words, received) => {
      const state = mock();
      rewrite(state, value);
      overview("orders");
      const settings = await screen.findByLabelText("Settings");
      expect(settings).toHaveTextContent(
        `${words}/meta/orders/example arrives as ${received}`,
      );
      await edit();
      await ready();
      expect(choice(option)).toBeChecked();
      expect(choice(option)).toHaveAccessibleDescription(received);
      expect(saveButton()).toBeDisabled();
    },
  );

  it("shows what becomes of the same request with each choice", async () => {
    const state = mock();
    const { draft } = rewrite(state);
    configuration("orders");
    await ready();
    const { host } = draft.address!;
    expect(choices().getByText(`${host}/meta/orders/example`)).toBeVisible();
    expect(choice("keep")).toHaveAccessibleDescription("/meta/orders/example");
    expect(choice("remove")).toHaveAccessibleDescription("/example");
    expect(choice("replace")).toHaveAccessibleDescription("/…/example");
    expect(screen.queryByText(/cookie/)).toBeNull();
    await chooseMode("remove");
    expect(screen.getByText(/cookie/)).toBeVisible();
    await chooseMode("replace");
    await type("New prefix", "v2/");
    await type("Path prefix", "/shop");
    expect(choices().getByText(`${host}/shop/example`)).toBeVisible();
    expect(choice("replace")).toHaveAccessibleDescription("/v2/example");
  });

  it("does not save a replacement without a path, and saves each choice", async () => {
    const state = mock();
    const api = rewrite(state);
    configuration("orders");
    await ready();
    await chooseMode("replace");
    await save();
    expect(field("New prefix")).toHaveFocus();
    expect(field("New prefix")).toBeInvalid();
    expect(api.draft).not.toHaveProperty("rewritePrefix");
    await type("New prefix", "/v2");
    await save();
    await screen.findByText("Draft saved.");
    expect(find(state, "orders").draft.rewritePrefix).toBe("/v2");
    await chooseMode("remove");
    await save();
    await waitFor(() =>
      expect(find(state, "orders").draft.rewritePrefix).toBe("/"),
    );
    await screen.findByText("Draft saved.");
    await chooseMode("keep");
    await save();
    await waitFor(() =>
      expect(find(state, "orders").draft).not.toHaveProperty("rewritePrefix"),
    );
  });

  it("brings back what was typed, and is no edit once it is as before", async () => {
    const state = mock();
    rewrite(state, "/v2");
    configuration("orders");
    await ready();
    await chooseMode("keep");
    expect(queryField("New prefix")).toBeNull();
    expect(saveButton()).toBeEnabled();
    await chooseMode("replace");
    expect(field("New prefix")).toHaveValue("v2");
    expect(saveButton()).toBeDisabled();
  });
});

describe("overview", () => {
  it("says the rate limit is counted by each replica, when the Gateway does so", async () => {
    const state = mock();
    const orders = find(state, "orders");
    orders.deployedSpec = {
      ...orders.deployedSpec!,
      rateLimit: { requests: 5, unit: "second" },
    };
    overview("orders");
    expect(
      await screen.findByText("5 requests per second"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "On each proxy replica. There are 4 now: up to 20 per second in total.",
      ),
    ).toBeVisible();
  });

  it("shows cause, remedy and cluster details of an error", async () => {
    mock();
    overview("payments");
    expect(
      await screen.findByRole("heading", { name: "Open it again" }),
    ).toBeInTheDocument();
    expect(await says(/^Stopped, to keep it safe/)).toHaveTextContent(
      "Varco took the route away",
    );
    expect(screen.getByText("Does not answer")).toBeInTheDocument();
    expect(screen.getByText(/allows access without a key/)).toBeInTheDocument();
    expect(
      screen.getByText(/Delete or correct the policy/),
    ).toBeInTheDocument();
    expect(screen.getByText("Details from the cluster")).toBeInTheDocument();
    expect(
      screen.getByText("AgentgatewayPolicy varco/allow-debug"),
    ).toBeInTheDocument();
  });

  it("tells what is wrong with a certificate and what to do, and that nothing was taken away", async () => {
    const state = mock();
    Object.assign(find(state, "orders"), {
      status: "error",
      reason: {
        code: "certificateInvalid",
        field: "address.host",
        message:
          "The certificate of api.example.com expired on 2026-12-05 11:03 UTC. Renew the certificate in the Secret api-example-com of the namespace of Varco.",
      },
    });
    overview("orders");
    expect(
      await screen.findByRole("heading", { name: "This API is in error" }),
    ).toBeInTheDocument();
    expect(screen.getByText(/expired on 2026-12-05 11:03 UTC/)).toBeVisible();
    expect(screen.getByText(/Secret api-example-com/)).toBeVisible();
    expect(screen.getByText(/nothing was taken away/)).toBeVisible();
    expect(screen.getByText(/ready again by themselves/)).toBeVisible();
    // The way out is outside the panel: no button pretends to fix it.
    expect(screen.queryByRole("button", { name: /certificate/i })).toBeNull();
  });

  it("shows why an API is waiting, and the previous address", async () => {
    mock();
    overview("weather");
    expect(
      await screen.findByRole("heading", { name: "Waiting for the cluster" }),
    ).toBeInTheDocument();
    expect(screen.getByText(/has not answered the check/)).toBeInTheDocument();
    expect(
      screen.getByText(/check address of the Gateway/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Address change in progress" }),
    ).toBeInTheDocument();
    const previous = screen.getByRole("group", { name: "Previous address" });
    expect(
      within(previous).getByText("api.example.com/forecast"),
    ).toBeVisible();
    expect(within(previous).getByText(/still answering/)).toBeVisible();
  });

  it("says the previous address keeps answering when the new one could not be prepared", async () => {
    const state = mock();
    Object.assign(find(state, "weather"), {
      status: "error",
      reason: {
        code: "addressConflict",
        message:
          "The HTTPRoute varco/theirs already holds api.example.com/forecast.",
      },
    });
    overview("weather");
    expect(
      await screen.findByRole("heading", { name: "This API is in error" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Address change failed" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/could not be prepared, so nothing was taken away/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/removed only after/)).not.toBeInTheDocument();
  });

  it("tells that withdrawing takes away the previous address too", async () => {
    mock();
    overview("weather");
    await screen.findByRole("heading", { name: "Address change in progress" });
    await userEvent.click(button("Withdraw"));
    expect(
      within(screen.getByRole("dialog")).getByText(
        /The previous address, which still answers, goes with it/,
      ),
    ).toBeInTheDocument();
  });

  it("lists the pending changes", async () => {
    mock();
    overview("payments");
    const table = await screen.findByRole("table", { name: "Pending changes" });
    expect(
      within(table).getByRole("row", { name: /Service port.*8080.*9090/ }),
    ).toBeInTheDocument();
    expect(
      within(table).getByRole("row", { name: /Rate limit.*None.*600/ }),
    ).toBeInTheDocument();
  });

  it("deploys the revision on screen, and claims no success", async () => {
    const state = mock();
    overview("payments");
    await userEvent.click(
      await screen.findByRole("button", { name: "Deploy changes" }),
    );
    expect(
      await screen.findByRole("heading", { name: "Waiting for the cluster" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/^Ready\./)).not.toBeInTheDocument();
    expect(sent).toEqual([
      {
        request: "POST /api/v1/apis/payments/deploy",
        body: { draftRevision: "2" },
      },
    ]);
    expect(find(state, "payments").pendingChanges).toBe(false);
  });

  it("says what the controller waits for, without blaming a stopped Varco", async () => {
    mock();
    overview("payments");
    await userEvent.click(
      await screen.findByRole("button", { name: "Deploy changes" }),
    );
    await screen.findByRole("heading", { name: "Waiting for the cluster" });
    expect(
      screen.getByText("The cluster has not applied the deploy yet."),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/says what Varco is waiting for/),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/check that Varco is running/),
    ).not.toBeInTheDocument();
  });

  it("shows how the deploy goes after one from the settings, without a click", async () => {
    const state = mock("editor", 1_500);
    const reports = find(state, "reports");
    reports.draft = {
      ...structuredClone(find(state, "orders").draft),
      address: {
        ...find(state, "orders").draft.address,
        pathPrefix: "/reports",
      },
    };
    reports.deployBlockers = [];
    const { router } = configuration("reports");
    await ready();
    await userEvent.click(button("Deploy"));
    await says(/^Waiting for the cluster to catch up/);
    expect(router.state.location.search).toBe("");
    expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
    await screen.findByText(/^Ready\./, {}, { timeout: 8_000 });
  }, 15_000);

  it("stays in the settings when the deploy fails, or when typing goes on", async () => {
    const state = mock();
    configuration("payments");
    await ready();
    saveElsewhere(state, "payments", "/pay");
    await userEvent.click(button("Deploy changes"));
    await screen.findByRole("alert", { name: "Deploy failed" });
    expect(field("Path prefix")).toBeInTheDocument();

    server.use(
      http.post("/api/v1/apis/payments/deploy", async () => {
        await delay(300);
        return HttpResponse.json(find(state, "payments"));
      }),
    );
    await userEvent.click(button("Deploy changes"));
    await type("Timeout in seconds", "7");
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "Deploying…" }),
      ).not.toBeInTheDocument(),
    );
    expect(field("Timeout in seconds")).toHaveValue("7");
  });

  it("deploys nothing when the draft changed meanwhile", async () => {
    const state = mock();
    overview("payments");
    await screen.findByRole("button", { name: "Deploy changes" });
    saveElsewhere(state, "payments", "/pay");
    await userEvent.click(button("Deploy changes"));
    expect(
      await screen.findByRole("alert", { name: "Deploy failed" }),
    ).toHaveTextContent("nothing was deployed");
    // The newer draft is on screen.
    expect(
      await screen.findByRole("row", {
        name: /Path prefix.*\/payments.*\/pay/,
      }),
    ).toBeInTheDocument();
    expect(find(state, "payments").status).toBe("error");
  });

  it("reports failed preliminary checks", async () => {
    const state = mock();
    overview("payments");
    await screen.findByRole("button", { name: "Deploy changes" });
    // The service disappears between the last reading and the deploy.
    find(state, "payments").draft = { protection: "protected" };
    await userEvent.click(button("Deploy changes"));
    const failure = await screen.findByRole("alert", { name: "Deploy failed" });
    expect(failure).toHaveTextContent("Nothing was written");
    expect(failure).toHaveTextContent("The backend is missing.");
  });

  it("does not report a deploy without an answer as done", async () => {
    mock();
    server.use(
      http.post("/api/v1/apis/payments/deploy", () => HttpResponse.error()),
    );
    overview("payments");
    await userEvent.click(
      await screen.findByRole("button", { name: "Deploy changes" }),
    );
    expect(
      await screen.findByRole("alert", { name: "Deploy failed" }),
    ).toHaveTextContent("It is not known whether the change was made");
  });

  it("discards the pending changes after asking", async () => {
    const state = mock();
    overview("payments");
    await userEvent.click(
      await screen.findByRole("button", { name: "Discard changes" }),
    );
    const dialog = within(screen.getByRole("dialog"));
    expect(sent).toEqual([]);
    await userEvent.click(
      dialog.getByRole("button", { name: "Discard changes" }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("table", { name: "Pending changes" }),
      ).not.toBeInTheDocument(),
    );
    expect(find(state, "payments").draft).toEqual(
      find(state, "payments").deployedSpec,
    );
  });

  it("discards nothing that appeared after the question", async () => {
    const state = mock();
    overview("payments");
    await userEvent.click(
      await screen.findByRole("button", { name: "Discard changes" }),
    );
    saveElsewhere(state, "payments", "/pay");
    readAgain();
    await screen.findByText("/pay");
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Discard changes",
      }),
    );
    expect(
      await screen.findByRole("alert", { name: "Discard failed" }),
    ).toHaveTextContent("nothing was discarded");
    expect(find(state, "payments").draft.address?.pathPrefix).toBe("/pay");
  });

  it("withdraws a deployed API after asking, and keeps its draft", async () => {
    const state = mock();
    overview("orders");
    await says(/^Ready\./);
    await userEvent.click(button("Withdraw"));
    expect(sent).toEqual([]);
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Withdraw",
      }),
    );
    // Nothing is claimed until the cluster has caught up.
    expect(await says(/^Being withdrawn/)).toBeInTheDocument();
    expect(sent).toEqual([{ request: "POST /api/v1/apis/orders/withdraw" }]);
    expect(find(state, "orders")).toMatchObject({
      deployed: false,
      status: "withdrawing",
    });
    expect(find(state, "orders").draft.address?.pathPrefix).toBe("/orders");
    expectUnavailable(button("Withdraw"), /nothing to withdraw/);
  });

  it("offers no withdraw for what was never deployed", async () => {
    mock();
    overview("reports");
    await screen.findByRole("button", { name: "Delete API" });
    expect(screen.queryByRole("button", { name: "Withdraw" })).toBeNull();
  });

  it("says why a withdraw was refused, and reads the API again", async () => {
    const state = mock();
    overview("orders");
    await says(/^Ready\./);
    // Withdrawn elsewhere after the page was read.
    find(state, "orders").deployed = false;
    delete find(state, "orders").deployedSpec;
    await userEvent.click(button("Withdraw"));
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Withdraw",
      }),
    );
    expect(
      await screen.findByRole("alert", { name: "Withdraw failed" }),
    ).toHaveTextContent("not deployed any more");
  });

  it("does not report a withdraw without an answer as done", async () => {
    mock();
    server.use(
      http.post("/api/v1/apis/orders/withdraw", () => HttpResponse.error()),
    );
    overview("orders");
    await says(/^Ready\./);
    await userEvent.click(button("Withdraw"));
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: "Withdraw",
      }),
    );
    expect(
      await screen.findByRole("alert", { name: "Withdraw failed" }),
    ).toHaveTextContent("It is not known whether the change was made");
  });

  it("says what a draft is missing, and holds the deploy", async () => {
    mock();
    const { router } = overview("reports");
    const blockers = await screen.findByRole("list", {
      name: "Deploy blockers",
    });
    expect(blockers).toHaveTextContent("The address is missing.");
    expect(blockers).toHaveTextContent("The backend is missing.");
    expectUnavailable(
      button("Deploy"),
      "Fix what the deploy checks list first.",
    );

    await userEvent.click(
      within(blockers).getByRole("link", { name: "Edit backend" }),
    );
    await ready();
    expect(router.state.location.search).toBe("?tab=configuration");
    expect(field("Service name")).toHaveFocus();
  });

  it("shows the ReferenceGrant to apply", async () => {
    mock();
    overview("orders-next");
    await screen.findByRole("list", { name: "Deploy blockers" });
    expect(screen.getByLabelText("ReferenceGrant YAML")).toHaveTextContent(
      "kind: ReferenceGrant",
    );
    expect(screen.getAllByText(/already uses this address/)).toHaveLength(1);
  });

  it("deploys a complete draft", async () => {
    const state = mock();
    find(state, "reports").deployBlockers = [];
    find(state, "reports").draft = find(state, "catalog").draft;
    state.apis = state.apis.filter((api) => api.name !== "catalog");
    overview("reports");
    await userEvent.click(
      await screen.findByRole("button", { name: "Deploy" }),
    );
    expect(
      await screen.findByRole("heading", { name: "Waiting for the cluster" }),
    ).toBeInTheDocument();
  });

  it("does not repeat a success that it cannot confirm", async () => {
    mock();
    overview("orders");
    expect(await says(/^Ready\./)).toBeInTheDocument();
    server.use(unavailable("/api/v1/apis/orders"));
    readAgain();
    expect(await says(/^Unknown\./)).toBeInTheDocument();
    expect(screen.queryByText(/^Ready\./)).not.toBeInTheDocument();
    expect(screen.getByText(/may be out of date/)).toBeInTheDocument();
    expect(screen.getByText(/at the last read/)).toBeInTheDocument();
  });

  it("does not claim from an old reading that a draft is complete", async () => {
    const state = mock();
    find(state, "reports").deployBlockers = [];
    overview("reports");
    expect(
      await screen.findByText("Nothing is missing: it can be deployed."),
    ).toBeInTheDocument();
    server.use(unavailable("/api/v1/apis/reports"));
    readAgain();
    expect(
      await screen.findByText("Nothing was missing at the last read."),
    ).toBeInTheDocument();
  });

  it("reports an API that does not exist", async () => {
    mock();
    overview("nothing");
    expect(
      await screen.findByRole("heading", {
        name: "There is no API with this name",
      }),
    ).toBeInTheDocument();
  });

  it("reports an API that could not be read, and tries again", async () => {
    mock();
    server.use(
      http.get(
        "/api/v1/apis/orders",
        () => new HttpResponse(null, { status: 501 }),
      ),
    );
    overview("orders");
    expect(
      await screen.findByRole("heading", { name: "The API could not be read" }),
    ).toBeInTheDocument();
    server.resetHandlers();
    mock();
    await userEvent.click(button("Try again"));
    expect(await says(/^Ready\./)).toBeInTheDocument();
  });
});

describe("configuration", () => {
  it("saves address, backend, protection and limit as draft", async () => {
    const state = mock();
    configuration("reports");
    await ready();
    expect(saveButton()).toBeDisabled();
    await choose("Gateway", "gateways/public");
    await choose("Host", "partner.example.com");
    await type("Path prefix", "/reports");
    await type("Service namespace", "shop");
    await type("Service name", "catalog");
    await type("Service port", "80");
    await choose("Protection", "public");
    await type("Rate limit, requests", "100");
    await choose("Rate limit unit", "second");
    await save();
    expect(await screen.findByText("Draft saved.")).toBeInTheDocument();
    expect(sent).toEqual([
      {
        request: "PUT /api/v1/apis/reports/draft",
        body: {
          draftRevision: "1",
          draft: {
            protection: "public",
            address: {
              gateway: { namespace: "gateways", name: "public" },
              host: "partner.example.com",
              pathPrefix: "/reports",
            },
            backend: {
              type: "service",
              service: { namespace: "shop", name: "catalog", port: 80 },
            },
            rateLimit: { requests: 100, unit: "second" },
          },
        },
      },
    ]);
    expect(find(state, "reports").deployed).toBe(false);
  });

  it("says which Secret holds the certificate of an HTTPS host, and that Varco does not make it", async () => {
    mock();
    configuration("reports");
    await ready();
    await choose("Gateway", "gateways/public");
    await choose("Host", "api.example.com");
    const note = screen.getByTestId("https-host");
    expect(note).toHaveTextContent("This host is served with HTTPS.");
    expect(note).toHaveTextContent("Secret api-example-com");
    expect(note).toHaveTextContent("Whoever runs Varco creates and renews it");
    // A host whose Secret is not told still says it is served with HTTPS.
    await choose("Host", "partner.example.com");
    expect(screen.getByTestId("https-host")).toHaveTextContent(
      "This host is served with HTTPS.",
    );
    expect(screen.getByTestId("https-host")).not.toHaveTextContent("Secret");
    // An HTTP host has none.
    await choose("Gateway", "gateways/internal");
    expect(screen.queryByTestId("https-host")).toBeNull();
  });

  it("tells that the limit counts per replica, and what happens beyond it", async () => {
    mock();
    configuration("reports");
    await ready();
    await choose("Gateway", "gateways/public");
    expect(
      screen.getByText(/Each proxy replica counts on its own/),
    ).toBeVisible();
    expect(screen.getByText(/refused with 429/)).toBeVisible();
    // The sum follows what is typed.
    await type("Rate limit, requests", "5");
    expect(
      screen.getByText(
        "4 replicas × 5 = up to 20 requests per minute in total",
      ),
    ).toBeVisible();
    expect(
      screen.getByText(/divide it by 4 and write the result above/),
    ).toBeVisible();
  });

  it("stops saying saved once the draft changes elsewhere", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await save();
    await screen.findByText("Draft saved.");
    saveElsewhere(state, "orders", "/theirs");
    readAgain();
    await waitFor(() => expect(field("Path prefix")).toHaveValue("/theirs"));
    expect(screen.queryByText("Draft saved.")).not.toBeInTheDocument();
  });

  it("saves an external backend", async () => {
    const state = mock();
    configuration("reports");
    await ready();
    await choose("Backend type", "external");
    await type("External host", "partner.example.com");
    await type("External port", "443");
    await save();
    await screen.findByText("Draft saved.");
    expect(find(state, "reports").draft.backend).toEqual({
      type: "external",
      external: { host: "partner.example.com", port: 443, tls: true },
    });
  });

  it("refuses an external host that is the proxy itself, before asking the server", async () => {
    mock();
    configuration("reports");
    await ready();
    await choose("Backend type", "external");
    await type("External host", "169.254.169.254");
    await type("External port", "80");
    await save();
    expect(
      screen.getByText(/Loopback, .this network. and link-local/),
    ).toBeInTheDocument();
    expect(field("External host")).toHaveAttribute("aria-invalid", "true");
    expect(sent).toEqual([]);
  });

  it("says that an external host gets no credentials, and is not checked", async () => {
    mock();
    configuration("reports");
    await ready();
    await choose("Backend type", "external");
    expect(
      screen.getByText(/Varco keeps no credentials for it/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/checks the certificate of the host/),
    ).toBeInTheDocument();
    await type("External host", "partner.example.com");
    await type("External port", "443");
    await save();
    await screen.findByText("Draft saved.");
    await close();
    expect(
      screen.getByText(
        /No credentials are sent. Varco does not check external hosts/,
      ),
    ).toBeInTheDocument();
  });

  it("keeps a change to a deployed API pending", async () => {
    mock();
    configuration("orders");
    await ready();
    await type("Service port", "9000");
    expect(screen.getByText("Deployed: 8080")).toBeInTheDocument();
    await save();
    expect(await screen.findByText("Awaits deploy")).toBeInTheDocument();
    await close();
    expect(
      screen.getByRole("table", { name: "Pending changes" }),
    ).toBeInTheDocument();
  });

  it("refuses a bad format before asking the server", async () => {
    mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/a//b");
    await type("Timeout in seconds", "100000");
    await save();
    expect(screen.getAllByRole("alert")).toHaveLength(2);
    expect(field("Path prefix")).toHaveFocus();
    expect(field("Path prefix")).toHaveAttribute("aria-invalid", "true");
    expect(sent).toEqual([]);
  });

  it("shows what the server refuses next to its field", async () => {
    mock();
    configuration("orders");
    await ready();
    await type("Service namespace", "kube-system");
    await save();
    expect(
      await screen.findByText("Backends in this namespace are not allowed."),
    ).toBeInTheDocument();
    expect(field("Service namespace")).toHaveValue("kube-system");
    expect(
      screen.getByRole("alert", { name: "The draft was not saved" }),
    ).toHaveTextContent("Your edits are still here");
  });

  it("keeps the edits across the tabs", async () => {
    mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await close();
    expect(
      screen.getByRole("heading", { name: "You have unsaved edits" }),
    ).toBeInTheDocument();
    await edit();
    expect(field("Path prefix")).toHaveValue("/mine");
    await userEvent.click(button("Undo edits"));
    expect(field("Path prefix")).toHaveValue("/orders");
  });

  it("holds deploy and discard while there are unsaved edits", async () => {
    mock();
    configuration("payments");
    await ready();
    await type("Path prefix", "/mine");
    await close();
    expectUnavailable(
      button("Deploy changes"),
      "Save or undo your edits first.",
    );
    expectUnavailable(
      button("Discard changes"),
      "Save or undo your edits first.",
    );
  });

  it("follows a new reading while nothing was typed", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    saveElsewhere(state, "orders", "/theirs");
    readAgain();
    await waitFor(() => expect(field("Path prefix")).toHaveValue("/theirs"));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("does not overwrite what is typed, and explains the change", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Service port", "9000");
    saveElsewhere(state, "orders", "/theirs");
    readAgain();
    const conflict = await screen.findByRole("alert", {
      name: "The draft changed elsewhere",
    });
    expect(field("Service port")).toHaveValue("9000");
    expect(field("Path prefix")).toHaveValue("/orders");
    expect(
      within(conflict).getByRole("row", { name: /Path prefix.*\/theirs/ }),
    ).toBeInTheDocument();
    expect(saveButton()).toBeDisabled();

    await userEvent.click(button("Keep my changes"));
    expect(field("Service port")).toHaveValue("9000");
    expect(field("Path prefix")).toHaveValue("/theirs");
    await save();
    await screen.findByText("Draft saved.");
    expect(find(state, "orders").draft).toMatchObject({
      address: { pathPrefix: "/theirs" },
      backend: { service: { port: 9000 } },
    });
  });

  it("does not jump to the other value while a conflict is open", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/orders2");
    saveElsewhere(state, "orders", "/theirs");
    readAgain();
    await screen.findByRole("alert", { name: "The draft changed elsewhere" });
    // Back to what was there at the start, on the way to something else.
    await userEvent.type(field("Path prefix"), "{Backspace}");
    expect(field("Path prefix")).toHaveValue("/orders");
    await userEvent.type(field("Path prefix"), "3");
    expect(field("Path prefix")).toHaveValue("/orders3");
  });

  it("changes nothing on an API being deleted", async () => {
    mock();
    configuration("legacy");
    await ready();
    expect(screen.getByText(/it cannot be changed/)).toBeInTheDocument();
    expect(field("Path prefix")).toBeDisabled();
  });

  it("explains a refused save without losing the input", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    saveElsewhere(state, "orders", "/theirs");
    await save();
    await screen.findByRole("alert", { name: "The draft changed elsewhere" });
    expect(field("Path prefix")).toHaveValue("/mine");
    expect(find(state, "orders").draft.address?.pathPrefix).toBe("/theirs");

    await userEvent.click(button("Use the saved draft"));
    expect(field("Path prefix")).toHaveValue("/theirs");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the input when saving gets no answer", async () => {
    mock();
    server.use(
      http.put("/api/v1/apis/orders/draft", () => HttpResponse.error()),
    );
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await save();
    expect(
      await screen.findByRole("alert", { name: "The draft was not saved" }),
    ).toHaveTextContent("It is not known whether the change was made");
    expect(field("Path prefix")).toHaveValue("/mine");
    expect(screen.queryByText("Draft saved.")).not.toBeInTheDocument();
  });

  it("notices that a save without an answer was done", async () => {
    const state = mock();
    server.use(
      http.put("/api/v1/apis/orders/draft", () => {
        saveElsewhere(state, "orders", "/mine");
        return HttpResponse.error();
      }),
    );
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await save();
    await waitFor(() => expect(saveButton()).toBeDisabled());
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByText(/^Unsaved edits/)).not.toBeInTheDocument();
  });

  it("locks the fields while saving", async () => {
    mock();
    server.use(
      http.put("/api/v1/apis/orders/draft", async () => {
        await delay("infinite");
      }),
    );
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await save();
    expect(field("Path prefix")).toBeDisabled();
    for (const saving of screen.getAllByRole("button", { name: "Saving…" })) {
      expect(saving).toBeDisabled();
    }
  });

  it("keeps the edits when the API is removed meanwhile", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    state.apis = state.apis.filter((api) => api.name !== "orders");
    readAgain();
    expect(
      await screen.findByRole("alert", { name: "This API no longer exists" }),
    ).toBeInTheDocument();
    expect(field("Path prefix")).toHaveValue("/mine");
  });
});

describe("capabilities", () => {
  it("hides what the chosen Gateway does not offer", async () => {
    mock();
    configuration("reports");
    await ready();
    await choose("Gateway", "gateways/internal");
    expect(queryField("Backend type")).not.toBeInTheDocument();
    expect(queryField("Protection")).not.toBeInTheDocument();
    expect(queryField("Rate limit, requests")).not.toBeInTheDocument();
    expect(field("Host")).toHaveValue("internal.example.com");
    // The draft is not made public by itself.
    expect(screen.getByRole("note")).toHaveTextContent("cannot require a key");
    await userEvent.click(button("Make it Public"));
    expect(
      screen.getByText("Public: it answers anyone, without a key."),
    ).toBeInTheDocument();

    await choose("Gateway", "gateways/public");
    expect(options("Protection")).toHaveLength(2);
    expect(field("Protection")).toHaveValue("public");
    expect(field("Rate limit, requests")).toBeInTheDocument();
    expect(field("Backend type")).toBeInTheDocument();
  });

  it("decides from the capabilities, not from the driver", async () => {
    const state = mock();
    for (const gateway of state.gateways) {
      gateway.driver = "agentgateway";
      gateway.gatewayClass = "agentgateway";
    }
    state.gateways[1]!.capabilities.rateLimitUnits = ["minute"];
    configuration("reports");
    await ready();
    await choose("Gateway", "gateways/internal");
    expect(options("Rate limit unit")).toEqual(["per minute"]);
    expect(queryField("Protection")).not.toBeInTheDocument();
    expect(screen.queryByText(/proxy replica/)).not.toBeInTheDocument();
  });

  it("keeps in sight settings that block a Gateway change", async () => {
    mock();
    configuration("payments");
    await ready();
    await choose("Gateway", "gateways/internal");
    expect(screen.getByText(/the draft has one of 600/)).toBeInTheDocument();
    await userEvent.click(button("Remove the limit"));
    expect(
      screen.queryByText(/the draft has one of 600/),
    ).not.toBeInTheDocument();
  });

  it("lets web pages call the API", async () => {
    mock();
    configuration("orders");
    await ready();
    expect(queryField("Browser methods")).not.toBeInTheDocument();
    const origins = "Web pages that can call it from the browser (CORS)";
    await userEvent.type(field(origins), "https://app.example.com/");
    await userEvent.tab();
    expect(await screen.findByRole("alert")).toHaveTextContent("not an origin");
    await userEvent.type(field(origins), "{Backspace}");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(field("Browser methods")).toHaveValue("");

    await choose("Gateway", "gateways/internal");
    expect(
      screen.getByText(/cannot answer browsers by itself/),
    ).toBeInTheDocument();
    await userEvent.click(button("Remove the browser settings"));
    expect(
      screen.queryByText(/cannot answer browsers by itself/),
    ).not.toBeInTheDocument();
  });

  it("flags an external backend that cannot be reached", async () => {
    mock();
    configuration("weather");
    await ready();
    await choose("Gateway", "gateways/internal");
    expect(screen.getByText(/cannot reach external hosts/)).toBeInTheDocument();
    await choose("Backend type", "service");
    expect(queryField("Backend type")).not.toBeInTheDocument();
  });

  it("says that a Gateway is not available, and why", async () => {
    const state = mock();
    state.gateways[0]!.available = false;
    state.gateways[0]!.unavailableReason = {
      code: "gatewayUnavailable",
      message: "ListenerSets are not allowed on this Gateway.",
    };
    configuration("orders");
    await ready();
    expect(options("Gateway")).toContain("gateways/public (unavailable)");
    expect(screen.getByRole("note")).toHaveTextContent(
      "ListenerSets are not allowed",
    );
  });
});

describe("read-only access", () => {
  it("shows everything and changes nothing", async () => {
    mock("read-only");
    overview("payments");
    expectUnavailable(
      await screen.findByRole("button", { name: "Deploy changes" }),
    );
    expectUnavailable(button("Discard changes"));
    // Who cannot change them can still read the settings.
    await userEvent.click(
      screen.getByRole("link", { name: "See the settings" }),
    );
    await ready();
    expect(field("Path prefix")).toBeDisabled();
    expect(field("Rate limit, requests")).toBeDisabled();
    expect(field("Rate limit unit")).toBeDisabled();
    expectUnavailable(saveButton());
  });

  it("keeps the edits when the permission is taken away", async () => {
    const state = mock();
    configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    state.me = createState("read-only").me;
    readAgain();
    expect(await screen.findByText(/can no longer change/)).toBeInTheDocument();
    expect(field("Path prefix")).toHaveValue("/mine");
    expect(field("Path prefix")).toBeDisabled();
  });
});

describe("unsaved edits and leaving", () => {
  const closing = () => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };

  it("asks before another page", async () => {
    mock();
    const { router } = configuration("orders");
    await ready();
    expect(closing()).toBe(false);
    await type("Path prefix", "/mine");
    expect(closing()).toBe(true);
    const history = () =>
      userEvent.click(
        within(screen.getByRole("navigation", { name: "Main" })).getByRole(
          "link",
          { name: "History" },
        ),
      );
    await history();
    await userEvent.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "Stay" }),
    );
    expect(router.state.location.pathname).toBe("/apis/orders");
    expect(field("Path prefix")).toHaveValue("/mine");

    await history();
    await userEvent.click(button("Discard edits and leave"));
    expect(router.state.location.pathname).toBe("/history");
    expect(window.sessionStorage.getItem("varco-unsaved:orders")).toBeNull();
    expect(closing()).toBe(false);
  });

  it("keeps them through a session that ends, and gives them back", async () => {
    const state = mock();
    const first = configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    state.signedIn = false;
    readAgain();
    expect(
      await screen.findByRole("heading", { name: "Redirecting to sign in" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(
      "Unsaved edits are kept",
    );
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      "/auth/login?returnTo=%2Fapis%2Forders%3Ftab%3Dconfiguration",
    );
    // The browser must not stand in the way of the login.
    expect(closing()).toBe(false);
    first.unmount();

    state.signedIn = true;
    configuration("orders");
    await ready();
    expect(field("Path prefix")).toHaveValue("/mine");
    expect(
      screen.getByRole("heading", { name: "Unsaved edits restored" }),
    ).toBeInTheDocument();
    await save();
    await screen.findByText("Draft saved.");
    expect(window.sessionStorage.getItem("varco-unsaved:orders")).toBeNull();
    expect(
      screen.queryByRole("heading", { name: "Unsaved edits restored" }),
    ).not.toBeInTheDocument();
  });

  it("keeps them when saving finds no session", async () => {
    const state = mock();
    const first = configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    state.signedIn = false;
    await save();
    await screen.findByRole("heading", { name: "Redirecting to sign in" });
    first.unmount();

    // Meanwhile somebody else saved: both are shown.
    state.signedIn = true;
    saveElsewhere(state, "orders", "/theirs");
    configuration("orders");
    await screen.findByRole("alert", { name: "The draft changed elsewhere" });
    expect(field("Path prefix")).toHaveValue("/mine");
  });

  it("stops calling them restored once they are gone", async () => {
    mock();
    const first = configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    first.unmount();

    configuration("orders");
    await ready();
    await type("Path prefix", "/orders");
    await type("Path prefix", "/other");
    expect(
      screen.queryByRole("heading", { name: "Unsaved edits restored" }),
    ).not.toBeInTheDocument();
  });

  it("says after signing out that they are kept", async () => {
    mock();
    const first = configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    await userEvent.click(button("Sign out"));
    await waitFor(() =>
      expect(replace).toHaveBeenCalledExactlyOnceWith("/signed-out"),
    );
    expect(closing()).toBe(false);
    first.unmount();
    open("/signed-out");
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Unsaved edits are kept",
    );
  });

  it("does not give them to another person", async () => {
    const state = mock();
    const first = configuration("orders");
    await ready();
    await type("Path prefix", "/mine");
    first.unmount();

    state.me.user = "oidc:other@example.com";
    const second = configuration("orders");
    await ready();
    expect(field("Path prefix")).toHaveValue("/orders");
    second.unmount();

    // Looking at the page did not throw away what is somebody else's.
    state.me.user = "oidc:operator@example.com";
    configuration("orders");
    await ready();
    expect(field("Path prefix")).toHaveValue("/mine");
  });
});
