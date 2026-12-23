// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { GateKind } from "@/components/gate";
import type { Verb } from "@/requests/use-requests";

type Item = Schemas["AccessRequest"];

export const pendingCount = (items: Item[]) =>
  items.filter((item) => item.state === "pending").length;

const answers = {
  approved: { gate: "ready", word: "Approved" },
  rejected: { gate: "error", word: "Rejected" },
  withdrawn: { gate: "draft", word: "Withdrawn" },
} as const satisfies Record<string, { gate: GateKind; word: string }>;

/** How a request is drawn, and the word next to it: its age while it waits. */
export function lookOf(
  item: Item,
  applying: Verb | undefined,
  now: number,
): { gate: GateKind; word: string } {
  if (item.state !== "pending") {
    return answers[item.state];
  }
  if (item.statusReason) {
    return { gate: "error", word: "Not applied" };
  }
  return {
    gate: "waiting",
    word: applying ? "Applying…" : ageOf(item.createdAt, now),
  };
}

const time = (value: string | undefined) => new Date(value ?? 0).getTime() || 0;

/** The requests to decide, the oldest first, and the answered, the last first. */
export function splitRequests(items: Item[]) {
  return {
    waiting: items
      .filter(({ state }) => state === "pending")
      .sort((a, b) => time(a.createdAt) - time(b.createdAt)),
    answered: items
      .filter(({ state }) => state !== "pending")
      .sort((a, b) => time(b.decidedAt) - time(a.decidedAt)),
  };
}

/** The requests with the search in the person, API, application, reason or state. */
export function selectRequests(items: Item[], search: string) {
  const wanted = search.trim().toLowerCase();
  return items.filter((item) =>
    [
      item.requester,
      item.apiName,
      item.application,
      item.reason ?? "",
      item.state,
    ]
      .join("\n")
      .toLowerCase()
      .includes(wanted),
  );
}

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;

const plural = (count: number, unit: string) =>
  `${count} ${unit}${count === 1 ? "" : "s"}`;

/** How long, in the largest unit that fits: "just now", "40 min", "3 hours". */
export function ageOf(since: string, now: number) {
  const elapsed = now - new Date(since).getTime();
  if (Number.isNaN(elapsed) || elapsed < minute) {
    return Number.isNaN(elapsed) ? since : "just now";
  }
  if (elapsed < hour) {
    return `${Math.floor(elapsed / minute)} min`;
  }
  if (elapsed < day) {
    return plural(Math.floor(elapsed / hour), "hour");
  }
  return plural(Math.floor(elapsed / day), "day");
}
