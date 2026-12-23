// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect, it } from "vitest";

import { topOf } from "@/apis/traffic-scale";

it.each([
  [0, 2],
  [1.5, 2],
  [3, 4],
  [5, 6],
  [10, 10],
  [11, 20],
  [612, 800],
  [9_100, 10_000],
])("puts the top of the axis for %d at %d", (highest, top) => {
  expect(topOf(highest)).toBe(top);
});
