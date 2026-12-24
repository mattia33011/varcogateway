// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { QueryClient } from "@tanstack/react-query";
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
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

function open(name: string) {
  const router = createMemoryRouter(routes, {
    initialEntries: [`/apis/${name}?tab=access`],
  });
  return { router, ...render(<App router={router} />) };
}

const box = (name: string) => screen.findByRole("region", { name });
/** Opens the Keys of a Consumer, and what can be done with them. */
const manage = async (name: string) => {
  const button = await screen.findByRole("button", { name: `Manage ${name}` });
  if (button.getAttribute("aria-expanded") === "false") {
    await userEvent.click(button);
  }
  return box(name);
};
const dialog = () => screen.findByRole("dialog");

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
  holds(
    "console",
    spies.map((spy) => spy.mock.calls),
  );
  return found;
}

/** Adds a key through the dialog and returns the value that is shown. */
async function addKey(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: "Add key" }));
  const form = within(await dialog());
  await user.type(form.getByLabelText("Name of the Consumer"), name);
  await user.click(form.getByRole("button", { name: "Create key" }));
  const value = await within(await dialog()).findByLabelText("Key value");
  return value.textContent;
}

describe("who has a Key", () => {
  it("shows each Consumer with its Keys and states", async () => {
    mock();
    open("orders");
    const webShop = within(await manage("web-shop"));
    expect(webShop.getAllByText("Active")).toHaveLength(2);
    const keys = within(
      webShop.getByRole("list", { name: "Keys of web-shop" }),
    );
    expect(keys.getByText("vk_3fa9…")).toBeInTheDocument();
    expect(keys.getByText(/by oidc:operator@example.com/)).toBeInTheDocument();
    expect(webShop.getByRole("button", { name: "New key" })).toBeEnabled();
    expect(
      webShop.getByRole("button", { name: "Remove access of web-shop" }),
    ).toBeEnabled();
    expect(
      within(await manage("back-office")).getByText("vk_77c1…"),
    ).toBeInTheDocument();
  });

  it("keeps the Keys folded, and opens by itself where something is wrong", async () => {
    mock();
    open("orders");
    const button = await screen.findByRole("button", {
      name: "Manage web-shop",
    });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("list", { name: "Keys of web-shop" })).toBeNull();
    cleanup();
    open("payments");
    expect(
      await screen.findByRole("button", { name: "Manage web-shop" }),
    ).toHaveAttribute("aria-expanded", "true");
  });

  it("explains an API that nobody can call", async () => {
    mock();
    open("reports");
    expect(
      await screen.findByText(/^Nobody yet\. Add key creates a Consumer/),
    ).toBeInTheDocument();
  });

  it("says that a public API needs no key", async () => {
    mock();
    open("catalog");
    expect(await screen.findByText(/This API is public/)).toBeInTheDocument();
  });

  it("shows a failing Access with its cause and remedy", async () => {
    mock();
    open("payments");
    const web = within(await manage("web-shop"));
    expect(web.getByText("Error")).toBeInTheDocument();
  });

  it("changes nothing for a reader", async () => {
    mock("read-only");
    open("orders");
    const webShop = within(await manage("web-shop"));
    for (const name of [
      "New key",
      "Remove access of web-shop",
      "Revoke key vk_3fa9 of web-shop",
    ]) {
      expectUnavailable(webShop.getByRole("button", { name }));
    }
    expectUnavailable(screen.getByRole("button", { name: "Add key" }));
    expectUnavailable(screen.getByRole("button", { name: "Grant access" }));
  });
});

describe("the check for leaks", () => {
  it("finds a value where it should not be", async () => {
    mock();
    open("orders");
    await box("web-shop");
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
});

describe("the key dialog", () => {
  it("shows a new key once, with a warning and a call example", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    const value = await addKey(user, "mobile-app");
    expect(value).toMatch(/^vk_[A-Z0-9]{64}$/);

    const shown = within(await dialog());
    expect(shown.getByRole("alert")).toHaveTextContent(
      "This is the only time you see it",
    );
    // The same panel as from a Consumer.
    expect(
      shown.getByRole("region", { name: "Key shown once" }),
    ).toHaveTextContent("Shown once");
    expect(shown.getByLabelText("Key value")).toHaveClass("font-mono");
    const example = shown.getByLabelText("Example call");
    expect(example).toHaveTextContent("https://api.example.com/orders");
    expect(example).toHaveTextContent("Authorization: Bearer $VARCO_KEY");

    await user.click(shown.getByRole("button", { name: "Copy key" }));
    expect(await navigator.clipboard.readText()).toBe(value);
    expect(await shown.findByText("Key copied.")).toBeInTheDocument();
    expect(shown.getByRole("button", { name: "Copied" })).toBeVisible();
    await user.click(shown.getByRole("button", { name: "Copy example" }));
    const copied = await navigator.clipboard.readText();
    expect(copied).toContain("Authorization: Bearer $VARCO_KEY");
    expect(copied).not.toContain(value);
  });

  it("keeps the value out of every place but the dialog, and loses it on close", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    const value = await addKey(user, "mobile-app");
    // While it is shown: only the dialog has it.
    await waitFor(() => expect(wheres(value)).toEqual([]));

    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body).not.toHaveTextContent(value);
    expect(wheres(value)).toEqual([]);
    // The new Consumer is on the page, without its key.
    const created = within(await box("mobile-app"));
    expect(created.getByText(value.slice(0, 8) + "…")).toBeInTheDocument();
    // Nothing brings it back: not opening the dialog again, nor reading again.
    await client.invalidateQueries();
    await user.click(screen.getByRole("button", { name: "Add key" }));
    expect(within(await dialog()).queryByLabelText("Key value")).toBeNull();
    expect(document.body).not.toHaveTextContent(value);
  });

  it("is not closed by Escape or a click outside while it shows the key", async () => {
    mock();
    // The page behind the dialog does not take pointer events.
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    open("orders");
    const value = await addKey(user, "mobile-app");
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toHaveTextContent(value);
    await user.click(document.querySelector("[data-slot=dialog-overlay]")!);
    expect(screen.getByRole("dialog")).toHaveTextContent(value);
  });

  it("keeps the focus inside, and gives it back when it closes", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    const trigger = await screen.findByRole("button", { name: "Add key" });
    await addKey(user, "mobile-app");
    expect(screen.getByRole("dialog")).toContainElement(
      document.activeElement as HTMLElement,
    );
    expect(screen.getByRole("dialog")).toHaveAccessibleName(
      "Key of mobile-app",
    );
    await user.tab();
    await user.tab();
    await user.tab();
    await user.tab();
    expect(screen.getByRole("dialog")).toContainElement(
      document.activeElement as HTMLElement,
    );
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(trigger).toHaveFocus());
  });

  it("says when the browser does not allow copying", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await addKey(user, "mobile-app");
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(
      new Error("denied"),
    );
    await user.click(screen.getByRole("button", { name: "Copy key" }));
    expect(
      await screen.findByText(/did not allow copying/),
    ).toBeInTheDocument();
  });

  it("points at an API that is not deployed yet", async () => {
    mock();
    const user = userEvent.setup();
    open("reports");
    await addKey(user, "mobile-app");
    expect(screen.getByRole("dialog")).toHaveTextContent(
      "This API is not deployed",
    );
  });

  it("asks for another name when it is taken, and shows no key", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await user.click(await screen.findByRole("button", { name: "Add key" }));
    const form = within(await dialog());
    await user.type(form.getByLabelText("Name of the Consumer"), "web-shop");
    await user.click(form.getByRole("button", { name: "Create key" }));
    const field = form.getByLabelText("Name of the Consumer");
    expect(await form.findByRole("alert")).toHaveTextContent(
      "A Consumer with this name exists",
    );
    expect(field).toHaveAccessibleDescription(/A Consumer with this name/);
    expect(field).toBeInvalid();
    expect(form.queryByLabelText("Key value")).toBeNull();
  });

  it("checks the name before asking the server", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await user.click(await screen.findByRole("button", { name: "Add key" }));
    const form = within(await dialog());
    await user.type(form.getByLabelText("Name of the Consumer"), "Not Valid");
    await user.click(form.getByRole("button", { name: "Create key" }));
    expect(await form.findByRole("alert")).toHaveTextContent(/lowercase/i);
  });

  it("starts empty every time", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await user.click(await screen.findByRole("button", { name: "Add key" }));
    await user.type(
      within(await dialog()).getByLabelText("Name of the Consumer"),
      "half-typed",
    );
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(screen.getByRole("button", { name: "Add key" }));
    expect(
      within(await dialog()).getByLabelText("Name of the Consumer"),
    ).toHaveValue("");
  });

  it("does not report a lost answer as a failure to create nothing", async () => {
    mock();
    server.use(
      http.post("/api/v1/apis/orders/keys", () => HttpResponse.error()),
    );
    const user = userEvent.setup();
    open("orders");
    await user.click(await screen.findByRole("button", { name: "Add key" }));
    const form = within(await dialog());
    await user.type(form.getByLabelText("Name of the Consumer"), "mobile-app");
    await user.click(form.getByRole("button", { name: "Create key" }));
    expect(await form.findByRole("alert")).toHaveTextContent(
      "A key may have been created",
    );
  });

  it("adds a key to a Consumer, with a note", async () => {
    const state = mock();
    const user = userEvent.setup();
    open("orders");
    const webShop = within(await manage("web-shop"));
    await user.click(webShop.getByRole("button", { name: "New key" }));
    const form = within(await dialog());
    await user.type(form.getByLabelText("Note (optional)"), "second laptop");
    await user.click(form.getByRole("button", { name: "Create key" }));
    const value = (await form.findByLabelText("Key value")).textContent;
    expect(wheres(value)).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const keys = within(
      (await box("web-shop")).querySelector("ul") as HTMLElement,
    );
    await waitFor(() => expect(keys.getAllByRole("listitem")).toHaveLength(2));
    expect(keys.getByText(/second laptop/)).toBeInTheDocument();
    expect(state.consumers[0]!.keys).toHaveLength(2);
  });
});

describe("revoking a key", () => {
  it("names the key and asks first", async () => {
    mock();
    const user = userEvent.setup();
    const calls = vi.fn();
    server.events.on("request:start", ({ request }) => {
      if (request.method === "DELETE") {
        calls(request.url);
      }
    });
    open("orders");
    const row = within(await manage("web-shop"));
    await user.click(
      row.getByRole("button", { name: "Revoke key vk_3fa9 of web-shop" }),
    );
    const asking = within(await dialog());
    expect(asking.getByRole("heading")).toHaveTextContent(
      "Revoke key vk_3fa9…?",
    );
    expect(asking.getByText(/web-shop stops being accepted/)).toBeVisible();
    await user.click(asking.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls).not.toHaveBeenCalled();

    await user.click(
      row.getByRole("button", { name: "Revoke key vk_3fa9 of web-shop" }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Revoke key" }),
    );
    expect(await row.findByText("Revoking")).toBeInTheDocument();
    expect(calls).toHaveBeenCalledOnce();
    expect(calls.mock.calls[0]![0]).toMatch(
      /\/consumers\/web-shop\/keys\/3fa9$/,
    );
    // The visible text is "Revoking…": the name starts with it (WCAG 2.5.3).
    expect(
      row.getByRole("button", { name: "Revoking key vk_3fa9 of web-shop" }),
    ).toBeDisabled();
  });

  it("says when the key is already gone", async () => {
    mock();
    server.use(
      http.delete("/api/v1/consumers/web-shop/keys/3fa9", () =>
        HttpResponse.json(
          { status: 404, code: "notFound", title: "There is no such key." },
          {
            status: 404,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const user = userEvent.setup();
    open("orders");
    await manage("web-shop");
    await user.click(
      await screen.findByRole("button", {
        name: "Revoke key vk_3fa9 of web-shop",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Revoke key" }),
    );
    expect(
      await screen.findByRole("alert", { name: "The key was not revoked" }),
    ).toHaveTextContent("no longer exists");
  });
});

describe("removing an Access", () => {
  it("names the Consumer and the API, then shows it removing", async () => {
    const state = mock();
    const user = userEvent.setup();
    open("orders");
    const row = within(await manage("back-office"));
    await user.click(
      row.getByRole("button", { name: "Remove access of back-office" }),
    );
    const asking = within(await dialog());
    expect(asking.getByRole("heading")).toHaveTextContent(
      "Remove the Access of back-office?",
    );
    expect(asking.getByText(/can no longer call orders/)).toBeVisible();
    await user.click(asking.getByRole("button", { name: "Remove Access" }));
    expect(await row.findByText("Removing")).toBeInTheDocument();
    expect(
      row.getByRole("button", { name: "Remove access of back-office" }),
    ).toBeDisabled();
    expect(
      state.apis[0]!.access.find((a) => a.consumerName === "back-office")!
        .status,
    ).toBe("removing");
  });

  it("goes once the cluster has caught up", async () => {
    mock("editor", 0);
    const user = userEvent.setup();
    open("orders");
    await manage("back-office");
    await user.click(
      await screen.findByRole("button", {
        name: "Remove access of back-office",
      }),
    );
    await user.click(
      within(await dialog()).getByRole("button", { name: "Remove Access" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "back-office" })).toBeNull(),
    );
  });
});

describe("granting an Access", () => {
  it("offers the Consumers without one, and grants it", async () => {
    const state = mock();
    const user = userEvent.setup();
    open("payments");
    await user.click(
      await screen.findByRole("button", { name: "Grant access" }),
    );
    const form = within(await dialog());
    const choice = await form.findByLabelText("Consumer");
    expect(
      within(choice)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["Choose a Consumer", "back-office"]);
    await user.selectOptions(choice, "back-office");
    await user.click(form.getByRole("button", { name: "Grant access" }));
    expect(await box("back-office")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(
      state.apis.find((api) => api.name === "payments")!.access,
    ).toHaveLength(2);
  });

  it("says when every Consumer has one", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await user.click(
      await screen.findByRole("button", { name: "Grant access" }),
    );
    expect(
      await within(await dialog()).findByText(/Every Consumer already has/),
    ).toBeInTheDocument();
  });
});

describe("an API that is gone", () => {
  it("shows the page of a missing API as missing", async () => {
    mock();
    open("nothing");
    expect(
      await screen.findByRole("heading", {
        name: "There is no API with this name",
      }),
    ).toBeInTheDocument();
  });
});
