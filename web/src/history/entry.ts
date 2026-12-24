// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

export type Entry = Schemas["HistoryEntry"];
export type ResourceType = Schemas["ResourceType"];

export const resourceTypeLabels: Record<ResourceType, string> = {
  api: "API",
  consumer: "Consumer",
  key: "Key",
  request: "Request",
  session: "Session",
};

/**
 * An entry written before a change and never closed. It also reads this way
 * for the few seconds a change takes, and for good if Varco stopped before
 * knowing whether it happened: the resources tell. Not a real failure.
 */
export const notConfirmed = (entry: Entry) => entry.confirmed === false;

/** Where an API or a Consumer name leads, unless that resource is gone. */
export function resourcePath(entry: Entry) {
  if (!entry.resourceName) {
    return undefined;
  }
  const gone =
    entry.action === "api.delete" || entry.action === "consumer.delete";
  if (gone) {
    return undefined;
  }
  if (entry.resourceType === "api") {
    return `/apis/${entry.resourceName}`;
  }
  return entry.resourceType === "consumer"
    ? `/consumers/${entry.resourceName}`
    : undefined;
}

/** The related name is the Consumer of an Access or of a key, or the API that
 * was copied or promoted. */
export function relatedPath(entry: Entry) {
  if (!entry.relatedName || entry.action === "consumer.delete") {
    return undefined;
  }
  return entry.action === "api.duplicate" || entry.action === "api.promote"
    ? `/apis/${entry.relatedName}`
    : `/consumers/${entry.relatedName}`;
}
