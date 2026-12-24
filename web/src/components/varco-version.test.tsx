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

function open(scenario: MockScenario, version?: string) {
  const state = createState(scenario);
  if (version) {
    state.me.version = version;
  }
  server.use(...createHandlers(state));
  const router = createMemoryRouter(routes, { initialEntries: ["/apis"] });
  render(<App router={router} />);
}

it("shows the version, and nothing else while it is the newest", async () => {
  open("editor");
  expect(await screen.findByText(/v0\.4\.1/)).toBeVisible();
  expect(
    screen.queryByRole("link", { name: /Update/ }),
  ).not.toBeInTheDocument();
});

it("leads to a newer version", async () => {
  open("warnings");
  expect(
    await screen.findByRole("link", {
      name: "Update to 0.5.0, opens in a new tab",
    }),
  ).toHaveAttribute(
    "href",
    "https://github.com/mattia33011/varcogateway/releases/tag/v0.5.0",
  );
});

it("names a build that is not a release", async () => {
  open("editor", "dev");
  expect(await screen.findByText("dev")).toBeVisible();
});
