// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { plainDay } from "@/hooks/dates";

/**
 * What is known of the last use of a Key, for who has to decide whether it can go.
 * It never says that a Key is not used when a Gateway does not tell.
 */
export function lastUse({
  lastUsedOn,
  useKnownSince,
  status,
}: Schemas["Key"]): string | undefined {
  if (lastUsedOn) {
    return `Last used on ${plainDay(lastUsedOn)}${
      useKnownSince ? "" : ". Not every Gateway tells the use of a Key"
    }`;
  }
  if (useKnownSince) {
    return `No use seen since ${plainDay(useKnownSince)}`;
  }
  return status === "active" ? "Last use not available" : undefined;
}
