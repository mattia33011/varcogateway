// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";

import { App } from "@/app";
import type { Problem } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";
import { expectUnavailable } from "@/test/unavailable";

function mock(scenario: MockScenario = "editor") {
  const state = createState(scenario);
  server.use(...createHandlers(state));
  const sent: unknown[] = [];
  server.events.removeAllListeners();
  server.events.on("request:start", ({ request }) => {
    if (request.method === "POST") {
      void request
        .clone()
        .json()
        .then((body: unknown) => sent.push(body));
    }
  });
  return { state, sent };
}

function open(path = "/apis") {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return router;
}

const newApi = () => screen.findByRole("button", { name: "New API" });

async function openDialog() {
  const button = await newApi();
  await waitFor(() => expect(button).toBeEnabled());
  await userEvent.click(button);
  return within(await screen.findByRole("dialog", { name: "New API" }));
}

async function submit(name: string) {
  const dialog = await openDialog();
  const field = dialog.getByRole("textbox", { name: "Name" });
  if (name) {
    await userEvent.type(field, name);
  }
  await userEvent.click(dialog.getByRole("button", { name: "Create draft" }));
  return { dialog, field };
}

const refuse = (problem: Problem) =>
  http.post("/api/v1/apis", () =>
    HttpResponse.json(problem, {
      status: problem.status,
      headers: { "Content-Type": "application/problem+json" },
    }),
  );

describe("API creation", () => {
  it("asks only for a name", async () => {
    mock();
    open();
    const dialog = await openDialog();
    expect(dialog.getAllByRole("textbox")).toHaveLength(1);
    expect(dialog.queryByRole("combobox")).not.toBeInTheDocument();
    expect(dialog.getByRole("textbox", { name: "Name" })).toHaveFocus();
  });

  it("creates a draft and goes to its page", async () => {
    const { state, sent } = mock();
    const router = open();
    await submit(" bookings ");
    expect(
      await screen.findByRole("heading", { level: 1, name: "bookings" }),
    ).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/apis/bookings");
    expect(sent).toEqual([{ name: "bookings" }]);
    expect(state.apis.map((api) => api.name)).toContain("bookings");

    // The list knows of it at once.
    const way = screen.getByRole("navigation", { name: "Breadcrumb" });
    await userEvent.click(within(way).getByRole("link", { name: "APIs" }));
    const list = await screen.findByRole("region", { name: "List of APIs" });
    await waitFor(() =>
      expect(list.querySelector('a[href="/apis/bookings"]')).not.toBeNull(),
    );
  });

  it("is offered when there is no API yet", async () => {
    const { state } = mock();
    state.apis = [];
    open();
    await screen.findByRole("heading", { name: "No APIs yet." });
    await submit("bookings");
    expect(
      await screen.findByRole("heading", { level: 1, name: "bookings" }),
    ).toBeInTheDocument();
  });

  it.each([
    ["", /Enter a name\./],
    ["Book Ings", /Use lowercase letters, digits and hyphens/],
    ["a".repeat(64), /Use at most 63 characters\./],
  ])("refuses %j before asking the server", async (name, message) => {
    const { sent } = mock();
    open();
    const { field } = await submit(name);
    await waitFor(() => expect(field).toHaveAttribute("aria-invalid", "true"));
    expect(field).toHaveAccessibleDescription(message);
    expect(sent).toEqual([]);
  });

  it.each([
    ["orders", "An API with this name already exists."],
    ["legacy", /is being deleted/],
  ])("explains why %s cannot be used", async (name, message) => {
    mock();
    const router = open();
    const { dialog, field } = await submit(name);
    expect(await dialog.findByRole("alert")).toHaveTextContent(message);
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveFocus();
    expect(router.state.location.pathname).toBe("/apis");

    // Another name is another question.
    await userEvent.type(field, "-two");
    await waitFor(() =>
      expect(dialog.queryByRole("alert")).not.toBeInTheDocument(),
    );
  });

  it("shows what the server finds wrong with the name", async () => {
    mock();
    server.use(
      refuse({
        status: 422,
        code: "validationFailed",
        title: "Not valid.",
        errors: [{ field: "name", message: "This name is reserved." }],
      }),
    );
    open();
    const { dialog, field } = await submit("bookings");
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      "This name is reserved.",
    );
    expect(field).toHaveAttribute("aria-invalid", "true");
  });

  it.each<[Problem, RegExp]>([
    [
      { status: 503, code: "clusterUnavailable", title: "No cluster." },
      /No cluster\./,
    ],
    [
      { status: 403, code: "forbidden", title: "Not for you." },
      /do not have permission/,
    ],
  ])("reports a refusal of $code and keeps the name", async (problem, text) => {
    mock();
    server.use(refuse(problem));
    open();
    const { dialog, field } = await submit("bookings");
    expect(await dialog.findByRole("alert")).toHaveTextContent(text);
    expect(field).toHaveValue("bookings");
    expect(field).not.toHaveAttribute("aria-invalid", "true");
    expect(dialog.getByRole("button", { name: "Create draft" })).toBeEnabled();
  });

  it("does not claim a failure when there is no answer", async () => {
    mock();
    server.use(http.post("/api/v1/apis", () => HttpResponse.error()));
    open();
    const { dialog } = await submit("bookings");
    expect(await dialog.findByRole("alert")).toHaveTextContent(
      "There was no answer. Check the list before trying again.",
    );
  });

  it("asks once while it waits", async () => {
    const { sent } = mock();
    server.use(
      http.post("/api/v1/apis", async () => {
        await delay("infinite");
        return undefined;
      }),
    );
    const router = open();
    const { dialog, field } = await submit("bookings");
    const button = await dialog.findByRole("button", { name: "Creating…" });
    expect(button).toBeDisabled();
    await userEvent.type(field, "{Enter}");
    expect(sent).toHaveLength(1);

    // Closing does not wait, and a late answer takes nobody anywhere.
    await userEvent.click(dialog.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/apis");
  });

  it("starts empty every time", async () => {
    mock();
    open();
    const { dialog } = await submit("orders");
    await dialog.findByRole("alert");
    await userEvent.keyboard("{Escape}");
    const again = await openDialog();
    expect(again.getByRole("textbox", { name: "Name" })).toHaveValue("");
    expect(again.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("is disabled for who may only read", async () => {
    mock("read-only");
    open();
    await screen.findByRole("region", { name: "List of APIs" });
    const button = await newApi();
    expectUnavailable(button);
    expect(button).toHaveAccessibleDescription(
      "You do not have permission to do this.",
    );
  });
});
