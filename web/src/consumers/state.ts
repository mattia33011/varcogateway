// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Consumer = Schemas["Consumer"];

export type ConsumerState =
  "deleting" | "error" | "waiting" | "active" | "unused";

/**
 * What to say of a Consumer as a whole: being deleted, else failing in a key or
 * an Access, else still catching up, else working. One with no live key and no
 * Access calls nothing: it is `unused`, not a success.
 */
export function stateOf(consumer: Consumer): ConsumerState {
  if (consumer.deleting) {
    return "deleting";
  }
  const parts = [...consumer.keys, ...consumer.apis];
  if (parts.some(({ status }) => status === "error")) {
    return "error";
  }
  if (
    parts.some(({ status }) =>
      ["waiting", "removing", "revoking"].includes(status),
    )
  ) {
    return "waiting";
  }
  return parts.length === 0 ? "unused" : "active";
}

/** Keys that still work or are about to: those being revoked and expired do not count. */
export const liveKeys = (consumer: Consumer) =>
  consumer.keys.filter(
    ({ status }) => status !== "revoking" && status !== "expired",
  );

/** Under way: read again sooner. */
export const catchingUp = (consumer: Consumer) =>
  ["deleting", "waiting"].includes(stateOf(consumer));
