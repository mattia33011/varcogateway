// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect } from "vitest";

import { notAllowed } from "@/session/permissions";

/**
 * A button that is unavailable for a reason: focusable (not `disabled`),
 * `aria-disabled`, and the reason is its accessible description.
 */
export function expectUnavailable(
  element: HTMLElement,
  reason: string | RegExp = notAllowed,
) {
  expect(element).toHaveAttribute("aria-disabled", "true");
  expect(element).toBeEnabled();
  expect(element).toHaveAccessibleDescription(reason);
}
