// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type {
  InvalidateQueryFilters,
  QueryClient,
} from "@tanstack/react-query";

/**
 * Milliseconds after a write at which what it touches is read again, besides
 * at once: the cluster takes seconds to catch up, and the regular reading may
 * be 10 seconds away. Only what is on screen is read.
 */
export const afterAWrite = [1_000, 2_000, 4_000];

/**
 * Reads again, at once and then in a short burst, what a write may have
 * changed. The first reading is the one the promise waits for. The later ones
 * are timers: they may outlive the screen that asked for them, and then they
 * find nothing on screen to read.
 */
export function rereadAfterWrite(
  client: QueryClient,
  filters: InvalidateQueryFilters[],
  /** What is read at once, if less than what is read later. */
  first: InvalidateQueryFilters[] = filters,
) {
  const read = (these: InvalidateQueryFilters[]) =>
    Promise.all(these.map((filter) => client.invalidateQueries(filter)));
  for (const delay of afterAWrite) {
    setTimeout(() => void read(filters), delay);
  }
  return read(first);
}
