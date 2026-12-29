// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { expect, test } from "vitest";

import { lastUse } from "@/consumers/last-use";

const key = {
  id: "key-a",
  prefix: "vk_a",
  createdAt: "2026-01-01T00:00:00Z",
  status: "active" as const,
};

test("the last use never says more than is known", () => {
  const lastUsedOn = "2026-12-29";
  const useKnownSince = "2026-12-01";
  expect(lastUse({ ...key, lastUsedOn, useKnownSince })).toBe(
    "Last used on Dec 29, 2026",
  );
  expect(lastUse({ ...key, useKnownSince })).toBe(
    "No use seen since Dec 1, 2026",
  );
  expect(lastUse({ ...key, lastUsedOn })).toMatch(
    /^Last used on Dec 29, 2026\. Not every Gateway tells/,
  );
  expect(lastUse(key)).toBe("Last use not available");
  // A Key that no Gateway has yet, or any more, has nothing to say.
  expect(lastUse({ ...key, status: "waiting" })).toBeUndefined();
  expect(lastUse({ ...key, status: "expired" })).toBeUndefined();
});
