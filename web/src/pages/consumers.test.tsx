// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { QueryClient } from "@tanstack/react-query";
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

const logs = ["log", "info", "warn", "error", "debug"] as const;
let spies: MockInstance<(...args: unknown[]) => void>[];

beforeEach(() => {
  spies = logs.map((method) =>
    vi.spyOn(console, method).mockImplementation(() => {}),
  );
});
afterEach(() => vi.restoreAllMocks());

function mock(scenario: MockScenario = "editor", settleAfter = 60_000) {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter }));
  return state;
}

function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return { router, ...render(<App router={router} />) };
}

const dialog = () => screen.findByRole("dialog");
/** The row of a Consumer in the table. */
const row = async (name: string) =>
  within(
    (await screen.findByRole("link", { name })).closest("tr") as HTMLElement,
  );

/** Everything a key value could be found in, outside the dialog that shows it. */
function wheres(value: string) {
  const found: string[] = [];
  const holds = (label: string, thing: unknown) =>
    JSON.stringify(thing)?.includes(value) && found.push(label);
  holds(
    "query cache",
    client
      .getQueryCache()
      .getAll()
      .map((query) => [query.queryKey, query.state]),
  );
  holds(
    "mutation cache",
    client
      .getMutationCache()
      .getAll()
      .map((mutation) => mutation.state),
  );
  holds("local storage", { ...window.localStorage });
  holds("session storage", { ...window.sessionStorage });
  holds("address", window.location.href);
  holds("title", document.title);
  holds("history state", window.history.state);
  holds(
    "console",
    spies.map((spy) => spy.mock.calls),
  );
  return found;
}

describe("the Consumer list", () => {
  it("shows each Consumer with its keys, its APIs and its state", async () => {
    mock();
    open("/consumers");
    const webShop = await row("web-shop");
    expect(webShop.getByText("vk_3fa9…")).toBeInTheDocument();
    expect(webShop.getByRole("link", { name: "orders" })).toHaveAttribute(
      "href",
      "/apis/orders?tab=access",
    );
    expect(webShop.getByRole("link", { name: "payments" })).toBeInTheDocument();
    // `payments` fails: the Consumer says so.
    expect(webShop.getAllByText("Error").length).toBeGreaterThan(0);
    const backOffice = await row("back-office");
    expect(backOffice.getByText("orders")).toBeInTheDocument();
    expect(backOffice.getAllByText("Active").length).toBeGreaterThan(0);
    expect(screen.getByRole("link", { name: "web-shop" })).toHaveAttribute(
      "href",
      "/consumers/web-shop",
    );
    expect(screen.getByText(/2 Consumers/)).toBeInTheDocument();
  });

  it("explains an empty list", async () => {
    const state = mock();
    state.consumers.length = 0;
    for (const api of state.apis) {
      api.access = [];
    }
    open("/consumers");
    expect(
      await screen.findByRole("heading", { name: "No Consumers yet" }),
    ).toBeInTheDocument();
  });

  it("says when the list cannot be read, and tries again", async () => {
    mock();
    let broken = true;
    server.use(
      http.get("/api/v1/consumers", () =>
        broken
          ? HttpResponse.json(
              { status: 403, code: "forbidden", title: "No." },
              {
                status: 403,
                headers: { "Content-Type": "application/problem+json" },
              },
            )
          : undefined,
      ),
    );
    const user = userEvent.setup();
    open("/consumers");
    expect(
      await screen.findByRole("heading", {
        name: "The Consumers could not be read",
      }),
    ).toBeInTheDocument();
    broken = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await row("web-shop")).toBeDefined();
  });

  it("disables New Consumer for a reader", async () => {
    mock("read-only");
    open("/consumers");
    await row("web-shop");
    expectUnavailable(screen.getByRole("button", { name: "New Consumer" }));
  });

  it("reaches New Consumer by keyboard for a reader, and sends nothing", async () => {
    mock("read-only");
    open("/consumers");
    await row("web-shop");
    const button = screen.getByRole("button", { name: "New Consumer" });
    const sent: string[] = [];
    server.events.removeAllListeners();
    server.events.on("request:start", ({ request }) => {
      sent.push(`${request.method} ${new URL(request.url).pathname}`);
    });
    button.focus();
    expect(button).toHaveFocus();
    await userEvent.keyboard("{Enter} ");
    await userEvent.click(button);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(sent).toEqual([]);
    server.events.removeAllListeners();
  });
});

describe("creating a Consumer", () => {
  async function fill(user: ReturnType<typeof userEvent.setup>, name: string) {
    await user.click(
      await screen.findByRole("button", { name: "New Consumer" }),
    );
    const form = within(await dialog());
    await user.type(form.getByLabelText("Name"), name);
    await user.click(form.getByRole("button", { name: "Create Consumer" }));
    return form;
  }

  it("creates it and opens its page, with no key yet", async () => {
    mock();
    const user = userEvent.setup();
    const { router } = open("/consumers");
    await fill(user, "mobile-app");
    expect(
      await screen.findByRole("heading", { level: 1, name: "mobile-app" }),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/consumers/mobile-app");
    expect(
      await screen.findByText(/This Consumer has no key/),
    ).toBeInTheDocument();
    expect(await screen.findByText(/No API has an Access/)).toBeInTheDocument();
  });

  it("checks the name before asking the server", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const form = await fill(user, "Not Valid");
    expect(await form.findByRole("alert")).toHaveTextContent(/lowercase/i);
    expect(form.getByLabelText("Name")).toBeInvalid();
  });

  it("says that a name that exists is not free", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const form = await fill(user, "web-shop");
    expect(await form.findByRole("alert")).toHaveTextContent(
      /not free.*still cites it/,
    );
    expect(form.getByLabelText("Name")).toBeInvalid();
  });

  it("explains that a name still cited by an Access is not free", async () => {
    const state = mock();
    // The Consumer is gone, but an Access of `orders` still cites it.
    state.consumers = state.consumers.filter(
      ({ name }) => name !== "back-office",
    );
    const user = userEvent.setup();
    open("/consumers");
    const form = await fill(user, "back-office");
    expect(await form.findByRole("alert")).toHaveTextContent(
      /would inherit what the old one was allowed/,
    );
    expect(form.getByLabelText("Name")).toHaveAccessibleDescription(
      /would inherit/,
    );
  });

  it("says that a name being deleted can be used once it is gone", async () => {
    const state = mock();
    state.consumers[0]!.deleting = true;
    const user = userEvent.setup();
    open("/consumers");
    const form = await fill(user, "web-shop");
    expect(await form.findByRole("alert")).toHaveTextContent(
      /being deleted.*used again once it is gone/,
    );
  });

  it("starts empty every time, and says when the answer is lost", async () => {
    mock();
    server.use(http.post("/api/v1/consumers", () => HttpResponse.error()));
    const user = userEvent.setup();
    open("/consumers");
    const form = await fill(user, "half-typed");
    expect(await form.findByRole("alert")).toHaveTextContent(
      /may have been created/,
    );
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: "New Consumer" }));
    expect(within(await dialog()).getByLabelText("Name")).toHaveValue("");
  });
});

describe("the Consumer page", () => {
  it("shows its Keys and the APIs it has access to", async () => {
    mock();
    open("/consumers/web-shop");
    const keys = within(
      await screen.findByRole("list", { name: "Keys of web-shop" }),
    );
    expect(keys.getByText("vk_3fa9…")).toBeInTheDocument();
    expect(keys.getByText(/by oidc:operator@example.com/)).toBeInTheDocument();
    const apis = within(screen.getByRole("list", { name: "APIs of web-shop" }));
    expect(apis.getByRole("link", { name: "orders" })).toHaveAttribute(
      "href",
      "/apis/orders?tab=access",
    );
    expect(apis.getByRole("link", { name: "payments" })).toBeInTheDocument();
    expect(apis.getByText("Error")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Delete the Consumer web-shop" }),
    ).toBeEnabled();
  });

  it("says when there is no such Consumer", async () => {
    mock();
    open("/consumers/nobody");
    expect(
      await screen.findByRole("heading", {
        name: "There is no Consumer with this name",
      }),
    ).toBeInTheDocument();
  });

  it("says when the Consumer cannot be read", async () => {
    mock();
    server.use(
      http.get("/api/v1/consumers/web-shop", () =>
        HttpResponse.json(
          { status: 500, code: "internal", title: "Broken." },
          {
            status: 500,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    open("/consumers/web-shop");
    expect(
      await screen.findByRole(
        "heading",
        { name: "The Consumer could not be read" },
        { timeout: 5_000 },
      ),
    ).toBeInTheDocument();
  });

  it("changes nothing for a reader", async () => {
    mock("read-only");
    open("/consumers/web-shop");
    await screen.findByRole("list", { name: "Keys of web-shop" });
    for (const name of [
      "Create Key",
      "Revoke key vk_3fa9 of web-shop",
      "Delete the Consumer web-shop",
    ]) {
      expectUnavailable(screen.getByRole("button", { name }));
    }
  });

  it("revokes a Key after asking, and shows it revoking", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Revoke key vk_3fa9 of web-shop",
      }),
    );
    const asking = within(await dialog());
    expect(asking.getByText(/stops being accepted by every API/)).toBeVisible();
    await user.click(asking.getByRole("button", { name: "Revoke key" }));
    const keys = within(screen.getByRole("list", { name: "Keys of web-shop" }));
    expect(await keys.findByText("Revoking")).toBeInTheDocument();
  });

  it("does not revoke when the question is cancelled", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Revoke key vk_3fa9 of web-shop",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Cancel" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByText("Revoking")).toBeNull();
  });
});

describe("deleting a Consumer", () => {
  it("names the consequences, then shows `deleting` until the server is done", async () => {
    mock("editor", 60_000);
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Delete the Consumer web-shop",
      }),
    );
    const asking = within(await dialog());
    expect(
      asking.getByRole("heading", { name: "Delete web-shop?" }),
    ).toBeInTheDocument();
    expect(asking.getByText(/stop working for good/)).toHaveTextContent(
      /Accesses are removed \(orders, payments\)/,
    );
    await user.click(asking.getByRole("button", { name: "Delete Consumer" }));
    expect(
      await screen.findByText("This Consumer is being deleted"),
    ).toBeInTheDocument();
    expect(await screen.findByText("Deleting")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Delete the Consumer web-shop" }),
    ).toBeDisabled();
    expect(screen.getByRole("button", { name: "Create Key" })).toBeDisabled();
    // The list says so too.
    await user.click(
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole(
        "link",
        { name: "Consumers" },
      ),
    );
    expect((await row("web-shop")).getByText("Deleting")).toBeInTheDocument();
  });

  it("says the Consumer is gone once the server has removed it", async () => {
    mock("editor", 0);
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Delete the Consumer web-shop",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Delete Consumer" }),
    );
    expect(
      await screen.findByRole("alert", { name: "This Consumer is gone" }),
    ).toBeInTheDocument();
  });

  it("asks nothing of the server when cancelled", async () => {
    const state = mock();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Delete the Consumer web-shop",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Cancel" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(state.consumers[0]!.deleting).toBe(false);
  });

  it("shows why it was refused", async () => {
    mock();
    server.use(
      http.delete("/api/v1/consumers/web-shop", () =>
        HttpResponse.json(
          { status: 403, code: "forbidden", title: "No." },
          {
            status: 403,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Delete the Consumer web-shop",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Delete Consumer" }),
    );
    expect(
      await screen.findByRole("alert", {
        name: "The Consumer was not deleted",
      }),
    ).toHaveTextContent("You do not have permission");
  });
});

describe("a new key from the Consumer page", () => {
  it("has a check for leaks that finds a value where it should not be", async () => {
    mock();
    open("/consumers/back-office");
    await screen.findByRole("list", { name: "Keys of back-office" });
    const value = "vk_PLANTED";
    expect(wheres(value)).toEqual([]);
    client.setQueryData(["planted"], { value });
    window.sessionStorage.setItem("planted", value);
    console.log(value);
    expect(wheres(value)).toEqual([
      "query cache",
      "session storage",
      "console",
    ]);
  });

  async function newKey(
    user: ReturnType<typeof userEvent.setup>,
    note: string,
  ) {
    await user.click(await screen.findByRole("button", { name: "Create Key" }));
    const form = within(await dialog());
    if (note) {
      await user.type(form.getByLabelText("Note (optional)"), note);
    }
    await user.click(form.getByRole("button", { name: "Create key" }));
    const value = await within(await dialog()).findByLabelText("Key value");
    return value.textContent;
  }

  it("shows the value once and leaves it in no cache, storage, address or log", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    const value = await newKey(user, "Laptop of Ada");
    expect(value).toMatch(/^vk_[A-Z0-9]{64}$/);
    expect(await dialog()).toHaveAccessibleName("Key of back-office");
    // No API: the example call says so instead of inventing an address.
    await waitFor(() => expect(wheres(value)).toEqual([]));

    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body).not.toHaveTextContent(value);
    expect(wheres(value)).toEqual([]);
    // The key is on the page, by prefix and note, without its value.
    const keys = within(
      await screen.findByRole("list", { name: "Keys of back-office" }),
    );
    expect(await keys.findByText(`${value.slice(0, 8)}…`)).toBeInTheDocument();
    expect(keys.getByText(/Laptop of Ada/)).toBeInTheDocument();
    await client.invalidateQueries();
    expect(document.body).not.toHaveTextContent(value);
    expect(wheres(value)).toEqual([]);
  });

  it("calls the real address of the API the Consumer has access to, and lets the person pick one", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    const value = await newKey(user, "");
    const form = within(await dialog());
    const example = await form.findByLabelText("Example call");
    await waitFor(() =>
      expect(example).toHaveTextContent('curl "https://api.example.com/'),
    );
    expect(example).not.toHaveTextContent("<address of the API>");
    const pick = await form.findByLabelText("For the API");
    await user.selectOptions(pick, "payments");
    expect(example).toHaveTextContent(
      'curl "https://api.example.com/payments"',
    );
    await user.selectOptions(pick, "orders");
    expect(example).toHaveTextContent('curl "https://api.example.com/orders"');
    expect(wheres(value)).toEqual([]);
  });

  it("calls with http when the API is in http", async () => {
    const state = mock();
    for (const api of state.apis) {
      if (api.url) {
        api.url = api.url.replace("https://", "http://");
      }
    }
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await newKey(user, "");
    const example = await within(await dialog()).findByLabelText(
      "Example call",
    );
    await waitFor(() =>
      expect(example).toHaveTextContent('curl "http://api.example.com/'),
    );
  });

  it("is not closed by Escape while it shows the key", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    const value = await newKey(user, "");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toHaveTextContent(value);
  });

  it("gives the focus back to the button when it closes", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    const trigger = await screen.findByRole("button", { name: "Create Key" });
    await newKey(user, "");
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(trigger).toHaveFocus());
  });
});

const keyChips = (list: HTMLElement) =>
  Array.from(list.querySelectorAll("code")).map((chip) => [
    chip.textContent,
    chip.getAttribute("data-key-status"),
  ]);

describe("the Consumers table", () => {
  it("shows the columns that the data has, and no last change", async () => {
    mock();
    open("/consumers");
    await row("web-shop");
    const table = within(await screen.findByRole("table"));
    expect(
      table.getAllByRole("columnheader").map((header) => header.textContent),
    ).toEqual([
      "Consumer",
      "Owner",
      "Key limit",
      "Keys",
      "APIs with access",
      "Actions",
    ]);
    expect(table.getByRole("link", { name: "web-shop" })).toHaveAttribute(
      "href",
      "/consumers/web-shop",
    );
  });

  it("shows Keys in each real state, one with none, and the Accesses", async () => {
    mock("key-states");
    open("/consumers");
    const acme = await row("partner-acme");
    const list = acme.getByRole("list", { name: "Keys of partner-acme" });
    const keys = within(list);
    expect(keyChips(list)).toEqual([
      ["vk_3pQx…", "active"],
      ["vk_9aLm…", "revoking"],
      ["vk_Zk4e…", "waiting"],
    ]);
    // A Key being revoked is struck through and says what it waits for.
    expect(keys.getByText("vk_9aLm…")).toHaveClass("line-through");
    expect(keys.getByText("vk_3pQx…")).not.toHaveClass("line-through");
    expect(
      keys.getByText(/confirmed once the Gateway refuses the key/),
    ).toBeVisible();
    expect(keys.getByText("Waiting")).toBeInTheDocument();
    expect(
      keys.getByRole("button", {
        name: "Revoking key vk_9aLm of partner-acme",
      }),
    ).toBeDisabled();
    expect(
      keys.getByRole("button", { name: "Revoke key vk_3pQx of partner-acme" }),
    ).toBeEnabled();
    // Its Accesses, each with its own state when it is not active.
    const apis = within(
      acme.getByRole("list", { name: "APIs of partner-acme" }),
    );
    expect(apis.getAllByRole("link").map((link) => link.textContent)).toEqual([
      "orders",
      "catalog",
      "weather",
    ]);
    expect(apis.getByText("Waiting")).toBeInTheDocument();

    const mobile = await row("mobile-app");
    expect(
      keyChips(mobile.getByRole("list", { name: "Keys of mobile-app" })),
    ).toEqual([
      ["vk_c2Wq…", "active"],
      ["vk_Lp0d…", "error"],
    ]);
    expect(mobile.getAllByText("Error").length).toBeGreaterThan(1);

    const job = await row("reporting-job");
    expect(job.getByText("No Key")).toBeInTheDocument();
    expect(
      job.queryByRole("list", { name: "Keys of reporting-job" }),
    ).toBeNull();
    expect(
      job.getByRole("button", { name: "Create Key for reporting-job" }),
    ).toBeEnabled();
  });

  it("tells what is true of revocation, the Backend and deleting", async () => {
    mock();
    open("/consumers");
    await row("web-shop");
    const notes = within(screen.getByRole("list", { name: "How Keys work" }));
    expect(
      notes.getByText(/stops working when the Gateway refuses it/),
    ).toHaveTextContent("about 12 seconds");
    expect(
      notes.getByText(/header that carries the Key is not forwarded/),
    ).toBeVisible();
    expect(
      notes.getByText(/revokes all the Keys of the Consumer/),
    ).toBeVisible();
    // The mockup said that a revoked Key gets 401 at once: it does not.
    expect(document.body).not.toHaveTextContent("401");
    expect(document.body).not.toHaveTextContent(/immediate/i);
  });

  it("asks before revoking a Key, and shows it revoking until the Gateway has refused it", async () => {
    const state = mock("key-states");
    const user = userEvent.setup();
    open("/consumers");
    const name = "Revoke key vk_c2Wq of mobile-app";
    await user.click(await screen.findByRole("button", { name }));
    const asking = within(await dialog());
    expect(
      asking.getByText(/stops being accepted by every API/),
    ).toHaveTextContent("about 12 seconds");
    // Cancelling changes nothing.
    await user.click(asking.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(state.consumers[3]!.keys[0]!.status).toBe("active");
    expect(screen.getByRole("button", { name })).toHaveFocus();

    await user.click(screen.getByRole("button", { name }));
    await user.click(
      within(await dialog()).getByRole("button", { name: "Revoke key" }),
    );
    const mobile = await row("mobile-app");
    expect(
      await mobile.findByText(/confirmed once the Gateway refuses/),
    ).toBeVisible();
    expect(mobile.getAllByText("Revoking").length).toBeGreaterThan(0);
    expect(state.consumers[3]!.keys[0]!.status).toBe("revoking");
  });

  it("changes nothing for a reader, and says why on focus", async () => {
    mock("read-only");
    const user = userEvent.setup();
    open("/consumers");
    await row("web-shop");
    for (const name of [
      "Revoke key vk_3fa9 of web-shop",
      "Create Key for web-shop",
      "New Consumer",
    ]) {
      expectUnavailable(screen.getByRole("button", { name }));
    }
    await user.click(
      screen.getByRole("button", { name: "Create Key for web-shop" }),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("scrolls inside its container, which the keyboard reaches", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    await row("web-shop");
    const region = screen.getByRole("region", { name: "Consumers table" });
    expect(region).toHaveClass("overflow-x-auto");
    expect(region).toHaveAttribute("tabindex", "0");
    await user.click(screen.getByRole("button", { name: "New Consumer" }));
    await user.keyboard("{Escape}");
    await user.tab();
    // The next stops, in order: the container, then the first link inside it.
    const stops: (string | null)[] = [];
    for (let i = 0; i < 3; i++) {
      stops.push(
        document.activeElement?.getAttribute("aria-label") ??
          document.activeElement?.textContent ??
          null,
      );
      await user.tab();
    }
    expect(stops).toContain("Consumers table");
  });

  it("starts a Key from a row, and shows its value once", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    await user.click(
      await screen.findByRole("button", { name: "Create Key for back-office" }),
    );
    const form = within(await dialog());
    expect(await dialog()).toHaveAccessibleName("New key for back-office");
    await user.click(form.getByRole("button", { name: "Create key" }));
    const value = (await within(await dialog()).findByLabelText("Key value"))
      .textContent;
    expect(value).toMatch(/^vk_[A-Z0-9]{64}$/);
    await waitFor(() => expect(wheres(value)).toEqual([]));
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body).not.toHaveTextContent(value);
    expect(wheres(value)).toEqual([]);
    expect(
      await (await row("back-office")).findByText(`${value.slice(0, 8)}…`),
    ).toBeInTheDocument();
  });
});

describe("the Consumers states", () => {
  it("is announced while it loads", async () => {
    mock();
    server.use(
      http.get("/api/v1/consumers", async () => {
        await delay(150);
        return undefined;
      }),
    );
    open("/consumers");
    expect(await screen.findByText("Loading Consumers…")).toBeInTheDocument();
    await row("web-shop");
  });

  it("invites the first Consumer, and opens the form from there", async () => {
    const state = mock();
    state.consumers.length = 0;
    for (const api of state.apis) {
      api.access = [];
    }
    const user = userEvent.setup();
    open("/consumers");
    expect(
      await screen.findByRole("heading", { name: "No Consumers yet" }),
    ).toBeInTheDocument();
    const first = screen.getByRole("button", {
      name: "Create the first Consumer",
    });
    await user.click(first);
    expect(await dialog()).toHaveAccessibleName("New Consumer");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(first).toHaveFocus());
  });

  it("keeps the call to create the first Consumer unavailable for a reader", async () => {
    const state = mock("read-only");
    state.consumers.length = 0;
    for (const api of state.apis) {
      api.access = [];
    }
    open("/consumers");
    await screen.findByRole("heading", { name: "No Consumers yet" });
    expectUnavailable(
      screen.getByRole("button", { name: "Create the first Consumer" }),
    );
  });
});

describe("the one-time Key panel", () => {
  async function shown(user: ReturnType<typeof userEvent.setup>) {
    await user.click(
      await screen.findByRole("button", { name: "Create Key for back-office" }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Create key" }),
    );
    const panel = within(
      await within(await dialog()).findByRole("region", {
        name: "Key shown once",
      }),
    );
    return { panel, value: panel.getByLabelText("Key value").textContent };
  }

  it("says that it is shown once and that only the hash is kept", async () => {
    mock();
    const { panel, value } = await (async () => {
      open("/consumers");
      return shown(userEvent.setup());
    })();
    expect(panel.getByText("Shown once")).toBeVisible();
    expect(panel.getByRole("alert")).toHaveTextContent(
      /only time you see it.*keeps only the hash/,
    );
    expect(panel.getByLabelText("Key value")).toHaveClass("font-mono");
    expect(value).toMatch(/^vk_/);
  });

  it("copies the value, announces it, and the button says it was done", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const { panel, value } = await shown(user);
    const status = panel.getByRole("status");
    expect(status).toBeEmptyDOMElement();
    await user.click(panel.getByRole("button", { name: "Copy key" }));
    expect(await navigator.clipboard.readText()).toBe(value);
    // The live region was there before the message: that is what is announced.
    expect(status).toHaveTextContent("Key copied.");
    expect(panel.getByRole("button", { name: "Copied" })).toBeVisible();
  });

  it.each([
    ["Enter", "{Enter}"],
    ["Space", " "],
  ])("copies with %s on the focused button", async (_, keys) => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const { panel, value } = await shown(user);
    const button = panel.getByRole("button", { name: "Copy key" });
    button.focus();
    await user.keyboard(keys);
    expect(await navigator.clipboard.readText()).toBe(value);
    expect(panel.getByRole("status")).toHaveTextContent("Key copied.");
  });

  it("says when the browser refuses to copy", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const { panel } = await shown(user);
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(
      new Error("denied"),
    );
    await user.click(panel.getByRole("button", { name: "Copy key" }));
    expect(panel.getByRole("status")).toHaveTextContent(
      /did not allow copying/,
    );
    expect(panel.getByRole("button", { name: "Copy key" })).toBeVisible();
  });

  it("keeps the focus in the dialog, and gives it back to the button", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers");
    const trigger = await screen.findByRole("button", {
      name: "Create Key for back-office",
    });
    await shown(user);
    for (let i = 0; i < 8; i++) {
      await user.tab();
      expect(screen.getByRole("dialog")).toContainElement(
        document.activeElement as HTMLElement,
      );
    }
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("is gone from the page, the caches and the history when the person leaves", async () => {
    mock();
    const user = userEvent.setup();
    const { router } = open("/consumers");
    const { value } = await shown(user);
    await act(() => router.navigate("/history"));
    await screen.findByRole("heading", { level: 1, name: "History" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body).not.toHaveTextContent(value);
    expect(wheres(value)).toEqual([]);
    expect(
      router.state.location.search + router.state.location.hash,
    ).not.toContain(value);
  });
});

describe("the owner and the Key limit", () => {
  /** web-shop owned by Dana with a limit of 1; back-office left as made by an Operator. */
  function owned(scenario: MockScenario = "editor") {
    const state = mock(scenario);
    const shop = state.consumers.find(({ name }) => name === "web-shop")!;
    shop.owner = "oidc:dana@example.com";
    shop.maxKeys = 1;
    return state;
  }
  const edit = (name: string) =>
    screen.findByRole("button", {
      name: `Edit owner and Key limit of ${name}`,
    });

  it("shows the owner and the limit in the table, and plainly that there is none", async () => {
    owned();
    open("/consumers");
    const shop = await row("web-shop");
    expect(shop.getByText("oidc:dana@example.com")).toBeInTheDocument();
    expect(shop.getByText("1 of 1 Keys")).toBeInTheDocument();
    expect(shop.getByText("Limit reached")).toBeInTheDocument();
    const office = await row("back-office");
    expect(office.getByText("No owner")).toBeInTheDocument();
    expect(office.getByText("No limit: it has no owner")).toBeInTheDocument();
  });

  it("says that an owned Consumer on the default limit has the default, with its count", async () => {
    const state = owned();
    delete state.consumers[0]!.maxKeys;
    open("/consumers");
    const shop = await row("web-shop");
    expect(shop.getByText("1 Key")).toBeInTheDocument();
    expect(shop.getByText("Default limit")).toBeInTheDocument();
  });

  it("does not count a Key that is being revoked", async () => {
    const state = owned();
    state.consumers[0]!.maxKeys = 5;
    state.consumers[0]!.keys.push({
      ...state.consumers[0]!.keys[0]!,
      id: "gone",
      prefix: "vk_gone",
      status: "revoking",
    });
    open("/consumers");
    expect(
      (await row("web-shop")).getByText("1 of 5 Keys"),
    ).toBeInTheDocument();
  });

  it("shows them on the page of the Consumer", async () => {
    owned();
    open("/consumers/web-shop");
    const box = within(
      await screen.findByRole("region", { name: "Owner and Key limit" }),
    );
    expect(box.getByText("oidc:dana@example.com")).toBeInTheDocument();
    expect(box.getByText("1 of 1 Keys")).toBeInTheDocument();
  });

  it("says there is no owner on the page of a Consumer made by an Operator", async () => {
    mock();
    open("/consumers/back-office");
    const box = within(
      await screen.findByRole("region", { name: "Owner and Key limit" }),
    );
    expect(box.getByText("No owner")).toBeInTheDocument();
    expect(box.getByText("No limit: it has no owner")).toBeInTheDocument();
  });

  it("sets the owner and the limit, and shows them at once", async () => {
    const state = mock();
    const user = userEvent.setup();
    open("/consumers");
    await user.click(await edit("back-office"));
    const form = within(await dialog());
    expect(await dialog()).toHaveAccessibleName("Edit back-office");
    await user.type(form.getByLabelText("Owner"), "oidc:lena@example.com");
    await user.type(form.getByLabelText("Key limit"), "8");
    await user.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const office = await row("back-office");
    expect(
      await office.findByText("oidc:lena@example.com"),
    ).toBeInTheDocument();
    expect(office.getByText("1 of 8 Keys")).toBeInTheDocument();
    expect(state.consumers[1]).toMatchObject({
      owner: "oidc:lena@example.com",
      maxKeys: 8,
    });
    expect(await edit("back-office")).toHaveFocus();
  });

  it("takes the limit away with an empty field, sending only the change", async () => {
    const state = owned();
    const user = userEvent.setup();
    const sent: unknown[] = [];
    server.events.on("request:start", async ({ request }) => {
      if (request.method === "PATCH") {
        sent.push(await request.clone().json());
      }
    });
    open("/consumers/web-shop");
    await user.click(await edit("web-shop"));
    const form = within(await dialog());
    expect(form.getByLabelText("Owner")).toHaveValue("oidc:dana@example.com");
    expect(form.getByLabelText("Key limit")).toHaveValue("1");
    await user.clear(form.getByLabelText("Key limit"));
    await user.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(sent).toEqual([{ maxKeys: null }]);
    expect(state.consumers[0]).toMatchObject({
      owner: "oidc:dana@example.com",
    });
    expect(state.consumers[0]!.maxKeys).toBeUndefined();
    server.events.removeAllListeners();
  });

  it("takes the owner away with an empty field", async () => {
    const state = owned();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(await edit("web-shop"));
    const form = within(await dialog());
    await user.clear(form.getByLabelText("Owner"));
    await user.click(form.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(state.consumers[0]!.owner).toBeUndefined();
    expect(await screen.findByText("No owner")).toBeInTheDocument();
  });

  it("sends nothing when nothing changed", async () => {
    owned();
    const user = userEvent.setup();
    let patched = 0;
    server.events.on("request:start", ({ request }) => {
      if (request.method === "PATCH") {
        patched += 1;
      }
    });
    open("/consumers/web-shop");
    await user.click(await edit("web-shop"));
    await user.click(
      within(await dialog()).getByRole("button", { name: "Save" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(patched).toBe(0);
    server.events.removeAllListeners();
  });

  it.each(["0", "-2", "1.5", "abc", "3 keys"])(
    "refuses the limit %s before asking the server",
    async (value) => {
      owned();
      const user = userEvent.setup();
      open("/consumers/web-shop");
      await user.click(await edit("web-shop"));
      const form = within(await dialog());
      const field = form.getByLabelText("Key limit");
      await user.clear(field);
      await user.type(field, value);
      await user.click(form.getByRole("button", { name: "Save" }));
      expect(await form.findByRole("alert")).toHaveTextContent(
        "The Key limit is a whole number, at least 1.",
      );
      expect(field).toHaveAttribute("aria-invalid", "true");
      expect(field).toHaveFocus();
      expect(await dialog()).toBeInTheDocument();
    },
  );

  it("shows the refusal of the server for the owner, in the field", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    await user.click(await edit("back-office"));
    const form = within(await dialog());
    await user.type(form.getByLabelText("Owner"), "dana");
    await user.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
      "Use the identity, such as oidc:name@example.com.",
    );
    expect(form.getByLabelText("Owner")).toHaveFocus();
    expect(form.getByLabelText("Owner")).toHaveAccessibleDescription(
      /Use the identity/,
    );
  });

  const refuse = (status: number, code: string, title: string) =>
    server.use(
      http.patch("/api/v1/consumers/:name", () =>
        HttpResponse.json(
          { status, code, title },
          {
            status,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );

  it.each([
    [404, "notFound", "Gone.", /no longer exists/],
    [
      409,
      "resourceDeleting",
      "Deleting.",
      /is being deleted: its owner and its Key limit can no longer be changed/,
    ],
    [403, "forbidden", "No.", /do not have permission/],
    [422, "unprocessable", "The Key limit is too high.", /too high/],
  ] as const)("says in clear words an answer %s %s", async (...answer) => {
    const [status, code, title, expected] = answer;
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    await user.click(await edit("back-office"));
    refuse(status, code, title);
    const form = within(await dialog());
    await user.type(form.getByLabelText("Key limit"), "4");
    await user.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByRole("alert")).toHaveTextContent(expected);
    // The dialog stays, so that nothing typed is lost.
    expect(await dialog()).toBeInTheDocument();
    expect(form.getByLabelText("Key limit")).toHaveValue("4");
  });

  it("says that the outcome is not known when there is no answer", async () => {
    mock();
    const user = userEvent.setup();
    open("/consumers/back-office");
    await user.click(await edit("back-office"));
    server.use(
      http.patch("/api/v1/consumers/:name", () => HttpResponse.error()),
    );
    const form = within(await dialog());
    await user.type(form.getByLabelText("Key limit"), "4");
    await user.click(form.getByRole("button", { name: "Save" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
      /may have been made: check the Consumer/,
    );
  });

  it("starts from the Consumer every time, and Cancel changes nothing", async () => {
    const state = owned();
    const user = userEvent.setup();
    open("/consumers/web-shop");
    await user.click(await edit("web-shop"));
    await user.type(within(await dialog()).getByLabelText("Key limit"), "9");
    await user.click(
      within(await dialog()).getByRole("button", { name: "Cancel" }),
    );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(state.consumers[0]!.maxKeys).toBe(1);
    await user.click(await edit("web-shop"));
    expect(within(await dialog()).getByLabelText("Key limit")).toHaveValue("1");
  });

  it("is unavailable for a reader, who reaches it and is told why", async () => {
    mock("read-only");
    const user = userEvent.setup();
    open("/consumers");
    await row("web-shop");
    const button = await edit("web-shop");
    expectUnavailable(button);
    await user.click(button);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("is unavailable on the page of a Consumer being deleted", async () => {
    const state = mock();
    state.consumers[0]!.deleting = true;
    open("/consumers/web-shop");
    expectUnavailable(
      await edit("web-shop"),
      "This Consumer is being deleted.",
    );
  });

  it("leaves the Key list and the revoke flow as they were", async () => {
    owned();
    const user = userEvent.setup();
    open("/consumers");
    await row("web-shop");
    await user.click(
      screen.getByRole("button", { name: "Revoke key vk_3fa9 of web-shop" }),
    );
    expect(await dialog()).toHaveAccessibleName("Revoke key vk_3fa9…?");
  });
});
