// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from "@testing-library/react";
import { createMemoryRouter } from "react-router";
import { expect, it } from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

function open(
  scenario: MockScenario = "editor",
  change: (state: ReturnType<typeof createState>) => void = () => {},
) {
  const state = createState(scenario);
  change(state);
  server.use(...createHandlers(state));
  const router = createMemoryRouter(routes, { initialEntries: ["/releases"] });
  render(<App router={router} />);
}

it("shows cached release notes with current and update badges", async () => {
  open("warnings");
  expect(
    await screen.findByRole("heading", { level: 1, name: "Release notes" }),
  ).toBeVisible();
  expect(await screen.findByText("Varco 0.5.0 is available")).toBeVisible();
  expect(screen.getByText("Update available")).toBeVisible();
  expect(screen.getByText("Current")).toBeVisible();
  expect(
    screen.getByText("Added warnings for certificates and expiring keys"),
  ).toBeVisible();
  expect(screen.getByRole("link", { name: "docs" })).toHaveAttribute(
    "href",
    "https://github.com/mattia33011/varcogateway",
  );
});

it("shows a warning when cached notes are stale", async () => {
  open("editor", (state) => {
    state.releases.stale = true;
  });
  expect(
    await screen.findByText("Release notes could not be refreshed"),
  ).toBeVisible();
});

it("explains when update checking is disabled", async () => {
  open("editor", (state) => {
    state.releases.enabled = false;
    state.releases.currentVersion = "dev";
    state.releases.items = [];
    delete state.releases.updatedAt;
  });
  expect(await screen.findByText("Update checks are disabled")).toBeVisible();
});

it("renders unsafe links as plain text", async () => {
  open("editor", (state) => {
    state.releases.items = [
      {
        version: "0.4.2",
        body: "Click [bad](javascript:alert(1)) now.",
        url: "https://github.com/mattia33011/varcogateway/releases/tag/v0.4.2",
        prerelease: false,
      },
    ];
  });
  expect(await screen.findByText(/Click bad now\./)).toBeVisible();
  expect(screen.queryByRole("link", { name: "bad" })).not.toBeInTheDocument();
});
