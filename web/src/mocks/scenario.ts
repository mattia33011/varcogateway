// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { scenarios, type MockScenario } from "@/mocks/state";

/** Kept for the tab: the mocked state is lost on every reload. */
export const scenarioKey = "varco-mock-scenario";

const parse = (value: string | null) =>
  scenarios.find((scenario) => scenario === value);

export const rememberScenario = (scenario: MockScenario) =>
  window.sessionStorage.setItem(scenarioKey, scenario);

/**
 * The scenario asked with `?mock=`, else the last one. The parameter is removed
 * from the address, or it would apply again after a login.
 */
export function takeScenario(): MockScenario {
  const url = new URL(window.location.href);
  const asked = parse(url.searchParams.get("mock"));
  if (asked) {
    rememberScenario(asked);
    url.searchParams.delete("mock");
    window.history.replaceState(window.history.state, "", url);
  }
  return asked ?? parse(window.sessionStorage.getItem(scenarioKey)) ?? "editor";
}
