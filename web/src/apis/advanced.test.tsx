// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { browser } from "@/session/browser";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

let sent: string[];

beforeEach(() => {
  vi.spyOn(browser, "replace").mockImplementation(() => {});
  sent = [];
  server.events.removeAllListeners();
  server.events.on("request:start", ({ request }) => {
    if (request.method !== "GET") {
      sent.push(`${request.method} ${new URL(request.url).pathname}`);
    }
  });
});

afterEach(() => {
  focusManager.setFocused(undefined);
  vi.restoreAllMocks();
});

function mock(scenario: MockScenario = "editor") {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter: 60_000 }));
  return state;
}

function open(name: string, search = "?tab=advanced") {
  const router = createMemoryRouter(routes, {
    initialEntries: [`/apis/${name}${search}`],
  });
  render(<App router={router} />);
  return router;
}

const button = (name: string | RegExp) => screen.getByRole("button", { name });
const dialog = () => within(screen.getByRole("dialog"));
const problem = (status: number, code: string) =>
  HttpResponse.json(
    { status, code, title: "Refused." },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );

/** As when the window gets the focus again after the cluster caught up. */
function readAgain(after = 70_000) {
  const later = Date.now() + after;
  vi.spyOn(Date, "now").mockReturnValue(later);
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
}

describe("YAML view", () => {
  it("shows the resource as the server gives it, read only", async () => {
    mock();
    open("orders");
    const region = await screen.findByRole("region", {
      name: "YAML of the Api resource",
    });
    expect(region).toHaveTextContent("kind: Api");
    expect(region).toHaveTextContent("name: orders");
    expect(region).toHaveTextContent("deployed:");
    expect(within(region).queryByRole("textbox")).toBeNull();
  });

  it("shows no value or hash of a key, even if the data holds them", async () => {
    const state = mock();
    // Injected into what the panel reads: nothing may render them.
    expect(state.apis[0]!.access.flatMap(({ keys }) => keys)).not.toHaveLength(
      0,
    );
    for (const access of state.apis[0]!.access) {
      for (const key of access.keys) {
        Object.assign(key, { value: "vk_injected_secret", hash: "injected-h" });
      }
    }
    open("orders");
    await screen.findByRole("region", { name: "YAML of the Api resource" });
    expect(document.body).not.toHaveTextContent(/injected/);
  });

  it("copies the YAML and says so", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    const region = await screen.findByRole("region", {
      name: "YAML of the Api resource",
    });
    const text = region.textContent;
    await user.click(button("Copy YAML"));
    expect(await screen.findByText("Copied.")).toBeInTheDocument();
    expect(await navigator.clipboard.readText()).toBe(text);
  });

  it("says when the copy did not work", async () => {
    mock();
    const user = userEvent.setup();
    open("orders");
    await screen.findByRole("region", { name: "YAML of the Api resource" });
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error());
    await user.click(button("Copy YAML"));
    expect(await screen.findByText(/Not copied/)).toBeInTheDocument();
  });

  it("lets the lines be wrapped, or not", async () => {
    mock();
    open("orders");
    const region = await screen.findByRole("region", {
      name: "YAML of the Api resource",
    });
    const pre = region.querySelector("pre")!;
    expect(pre).toHaveClass("whitespace-pre");
    await userEvent.click(screen.getByLabelText("Wrap lines"));
    expect(pre).toHaveClass("whitespace-pre-wrap");
  });

  it("says that the API is gone", async () => {
    mock();
    server.use(
      http.get("/api/v1/apis/orders/yaml", () => problem(404, "notFound")),
    );
    open("orders");
    expect(
      await screen.findByRole("alert", { name: "This API no longer exists" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy YAML" })).toBeDisabled();
  });

  it("says why it could not be read, and tries again", async () => {
    mock();
    let fail = true;
    server.use(
      http.get("/api/v1/apis/orders/yaml", () =>
        fail ? HttpResponse.error() : new HttpResponse("kind: Api\n"),
      ),
    );
    open("orders");
    const alert = await screen.findByRole(
      "alert",
      { name: "The YAML could not be read" },
      { timeout: 5_000 },
    );
    expect(alert).toHaveTextContent("cannot be reached");
    fail = false;
    await userEvent.click(
      within(alert).getByRole("button", { name: "Try again" }),
    );
    expect(
      await screen.findByRole("region", { name: "YAML of the Api resource" }),
    ).toHaveTextContent("kind: Api");
  }, 10_000);
});

describe("delete", () => {
  it("asks first, names what follows, and needs the name typed", async () => {
    mock();
    open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    expect(sent).toEqual([]);
    const ask = dialog();
    expect(ask.getByRole("heading", { name: "Delete orders?" })).toBeVisible();
    expect(screen.getByRole("dialog")).toHaveTextContent(
      /draft and its Accesses \(web-shop, back-office\)/,
    );
    expect(screen.getByRole("dialog")).toHaveTextContent(
      /Keys and the Consumers stay/,
    );
    const confirm = ask.getByRole("button", { name: "Delete API" });
    expect(confirm).toBeDisabled();
    const input = ask.getByLabelText("Type orders to confirm");
    await userEvent.type(input, "order");
    expect(confirm).toBeDisabled();
    await userEvent.type(input, "s");
    expect(confirm).toBeEnabled();
    expect(sent).toEqual([]);
  });

  it("does nothing when the question is closed", async () => {
    mock();
    open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    await userEvent.type(dialog().getByLabelText(/Type orders/), "orders");
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent).toEqual([]);
    // Asked again, the name is to be typed again.
    await userEvent.click(button("Delete API"));
    expect(dialog().getByLabelText(/Type orders/)).toHaveValue("");
  });

  it("shows `deleting` until the server confirms, then leaves for the list", async () => {
    const state = mock();
    const router = open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    await userEvent.type(
      dialog().getByLabelText(/Type orders/),
      "orders{Enter}",
    );
    expect(await screen.findByText(/^Being deleted/)).toBeInTheDocument();
    expect(sent).toEqual(["DELETE /api/v1/apis/orders"]);
    expectUnavailable(button("Deleting…"), "The API is being deleted.");
    expectUnavailable(button("Withdraw"), "The API is being deleted.");
    expect(router.state.location.pathname).toBe("/apis/orders");
    // The cluster has caught up: the API is gone.
    expect(state.apis.some(({ name }) => name === "orders")).toBe(true);
    readAgain();
    await vi.waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis"),
    );
    expect(state.apis.some(({ name }) => name === "orders")).toBe(false);
    expect(state.consumers.length).toBeGreaterThan(0);
  });

  it("deletes a draft that was never deployed", async () => {
    mock();
    const router = open("reports", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    expect(screen.getByRole("dialog")).not.toHaveTextContent(/stops answering/);
    await userEvent.type(
      dialog().getByLabelText(/Type reports/),
      "reports{Enter}",
    );
    expect(await screen.findByText(/^Being deleted/)).toBeInTheDocument();
    readAgain();
    await vi.waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis"),
    );
  });

  it("confirms only Delete as destructive: a withdrawal can be undone", async () => {
    mock();
    open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    expect(
      dialog().getByRole("button", { name: "Delete API" }),
    ).toHaveAttribute("data-variant", "destructive");
    await userEvent.keyboard("{Escape}");
    await userEvent.click(button("Withdraw"));
    const confirm = dialog().getByRole("button", { name: "Withdraw" });
    expect(confirm).not.toHaveAttribute("data-variant", "destructive");
  });

  it("is disabled for a read-only person, as is the withdraw", async () => {
    mock("read-only");
    open("orders", "");
    expectUnavailable(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    expectUnavailable(button("Withdraw"));
  });

  it("says why it was refused, by its code", async () => {
    mock();
    server.use(
      http.delete("/api/v1/apis/orders", () => problem(403, "forbidden")),
    );
    open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    await userEvent.type(
      dialog().getByLabelText(/Type orders/),
      "orders{Enter}",
    );
    expect(
      await screen.findByRole("alert", { name: "Delete failed" }),
    ).toHaveTextContent("You do not have permission");
    expect(screen.queryByText(/^Being deleted/)).toBeNull();
  });

  it("does not report a delete without an answer as done", async () => {
    mock();
    server.use(http.delete("/api/v1/apis/orders", () => HttpResponse.error()));
    const router = open("orders", "");
    await userEvent.click(
      await screen.findByRole("button", { name: "Delete API" }),
    );
    await userEvent.type(
      dialog().getByLabelText(/Type orders/),
      "orders{Enter}",
    );
    expect(
      await screen.findByRole("alert", { name: "Delete failed" }),
    ).toHaveTextContent("It is not known whether the change was made");
    expect(router.state.location.pathname).toBe("/apis/orders");
  });

  it.each(["", "?tab=configuration", "?tab=traffic", "?tab=test"])(
    "leaves %s for the list, which says why, when somebody else deleted it",
    async (search) => {
      const state = mock();
      const router = open("orders", search);
      await screen.findByRole("heading", { level: 1, name: "orders" });
      state.apis = state.apis.filter(({ name }) => name !== "orders");
      readAgain();
      expect(
        await screen.findByText(
          (_, element) =>
            element?.tagName === "P" &&
            element.textContent === "The API orders was deleted.",
        ),
      ).toBeInTheDocument();
      expect(router.state.location.pathname).toBe("/apis");
      expect(screen.queryByText(/no longer exists/)).not.toBeInTheDocument();
      // The focus moves in an effect, which may run after the text is there.
      await vi.waitFor(() =>
        expect(screen.getByRole("heading", { level: 1 })).toHaveFocus(),
      );
    },
  );
});
