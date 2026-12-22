// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

export type Entry = Schemas["HistoryEntry"];
export type ResourceType = Schemas["ResourceType"];

/** What each action of the contract says, in words for who reads the history. */
export const actionLabels: Record<Entry["action"], string> = {
  "session.login": "Signed in",
  "session.logout": "Signed out",
  "api.create": "Created an API",
  "api.saveDraft": "Saved a draft",
  "api.deploy": "Deployed an API",
  "api.withdraw": "Withdrew an API",
  "api.discardChanges": "Discarded the changes of an API",
  "api.delete": "Deleted an API",
  "access.grant": "Granted an Access",
  "access.remove": "Removed an Access",
  "consumer.create": "Created a Consumer",
  "consumer.update": "Changed the owner or Key limit of a Consumer",
  "consumer.delete": "Deleted a Consumer",
  "request.create": "Asked for access",
  "request.approve": "Approved a request",
  "request.reject": "Rejected a request",
  "request.withdraw": "Withdrew a request",
  "key.create": "Issued a key",
  "key.revoke": "Revoked a key",
};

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

/** The related name is the Consumer of an Access or of a key. */
export const relatedPath = (entry: Entry) =>
  entry.relatedName && entry.action !== "consumer.delete"
    ? `/consumers/${entry.relatedName}`
    : undefined;
