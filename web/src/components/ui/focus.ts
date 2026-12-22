// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/**
 * The keyboard focus of every control: a ring in the accent color, set off from
 * the control by a gap of the background. The accent reaches 3:1 against every
 * surface in both modes (see styles/tokens.test.ts).
 */
export const focusRing =
  "outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background";

/** The invalid state of a field: a danger border and a ring of the same color. */
export const invalidRing =
  "aria-invalid:border-destructive aria-invalid:ring-2 aria-invalid:ring-destructive/30";
