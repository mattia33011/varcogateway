// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Item = Schemas["AccessRequest"];
type State = Schemas["RequestState"];

/** The pills, the pending ones first: they are what the screen is for. */
export const filters = [
  { value: "pending", label: "Pending" },
  { value: "approved", label: "Approved" },
  { value: "rejected", label: "Rejected" },
  { value: "withdrawn", label: "Withdrawn" },
  { value: "all", label: "All" },
] as const;
export type Filter = (typeof filters)[number]["value"];

/** What the screen opens on, and what an unknown value falls back to. */
export const defaultFilter: Filter = "pending";

export const parseFilter = (value: string | null): Filter =>
  filters.find((filter) => filter.value === value)?.value ?? defaultFilter;

export function countByFilter(items: Item[]) {
  const count = (state: State) =>
    items.filter((item) => item.state === state).length;
  return {
    pending: count("pending"),
    approved: count("approved"),
    rejected: count("rejected"),
    withdrawn: count("withdrawn"),
    all: items.length,
  } satisfies Record<Filter, number>;
}

export const pendingCount = (items: Item[]) =>
  items.filter((item) => item.state === "pending").length;

/** The requests of a filter that have the search in the person, API, application or reason. */
export function selectRequests(items: Item[], filter: Filter, search: string) {
  const wanted = search.trim().toLowerCase();
  return items.filter(
    (item) =>
      (filter === "all" || item.state === filter) &&
      (!wanted ||
        [item.requester, item.apiName, item.application, item.reason ?? ""]
          .join("\n")
          .toLowerCase()
          .includes(wanted)),
  );
}

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;

/** How long ago, in the largest unit that fits: "just now", "40 min", "3 h", "2 d". */
export function ageOf(time: string, now: number) {
  const elapsed = now - new Date(time).getTime();
  if (Number.isNaN(elapsed) || elapsed < minute) {
    return Number.isNaN(elapsed) ? time : "just now";
  }
  if (elapsed < hour) {
    return `${Math.floor(elapsed / minute)} min`;
  }
  if (elapsed < day) {
    return `${Math.floor(elapsed / hour)} h`;
  }
  return `${Math.floor(elapsed / day)} d`;
}
