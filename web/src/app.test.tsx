// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter } from "react-router";
import { beforeEach, describe, expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  render(<App router={router} />);
  return router;
}

const heading = (name: string) =>
  screen.findByRole("heading", { level: 1, name });

describe("panel", () => {
  beforeEach(() => server.use(...createHandlers(createState())));

  it("opens on the APIs page", async () => {
    const router = open("/");
    expect(await heading("APIs")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/apis");
  });

  it("navigates from the sidebar and marks the current page", async () => {
    open("/apis");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    for (const name of ["Consumers", "History", "APIs"]) {
      const link = within(nav).getByRole("link", { name });
      await userEvent.click(link);
      expect(await heading(name)).toBeInTheDocument();
      expect(link).toHaveAttribute("aria-current", "page");
      expect(link).toHaveAttribute("data-active", "true");
    }
  });

  it("shows what the API answers in the sidebar", async () => {
    open("/apis");
    expect(
      await screen.findByText("oidc:operator@example.com"),
    ).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(await within(nav).findByText("7")).toBeInTheDocument();
    expect(await within(nav).findByText("2")).toBeInTheDocument();
  });

  it("reports an unknown address", async () => {
    open("/nothing/here");
    expect(await heading("Page not found")).toBeInTheDocument();
  });

  it("applies and remembers the chosen theme", async () => {
    open("/apis");
    expect(document.documentElement).toHaveAttribute(
      "data-theme",
      "menta-light",
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Theme: System" }),
    );
    await userEvent.click(
      await screen.findByRole("menuitemradio", { name: "Dark" }),
    );
    expect(document.documentElement).toHaveAttribute("data-theme", "menta");
    expect(window.localStorage.getItem("varco-theme")).toBe("dark");
  });
});

describe("panel with a stored theme", () => {
  it("starts with it, even without a backend", async () => {
    server.use(...createHandlers(createState()));
    window.localStorage.setItem("varco-theme", "dark");
    open("/apis");
    expect(await heading("APIs")).toBeInTheDocument();
    expect(document.documentElement).toHaveAttribute("data-theme", "menta");
  });
});
