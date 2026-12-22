// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { network } from "virtual:msw";

import { createHandlers } from "@/mocks/handlers";
import { rememberScenario, takeScenario } from "@/mocks/scenario";
import { createState } from "@/mocks/state";

export async function startMocks() {
  const state = createState(takeScenario());
  network.configure({
    // Pages and files pass through quietly; the API has its own last handler.
    onUnhandledFrame: "bypass",
    handlers: createHandlers(state, {
      // Signing out leads to a new page, which has to remember it.
      onLogout: () => rememberScenario("signed-out"),
    }),
  });
  await network.enable();
}
