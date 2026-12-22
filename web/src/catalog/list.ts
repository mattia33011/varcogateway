// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Item = Schemas["CatalogApi"];

/** The pills of the catalog. */
export const filters = [
  { value: "all", label: "All" },
  { value: "granted", label: "Has access" },
  { value: "pending", label: "Pending" },
  { value: "requestable", label: "Can request" },
] as const;
export type Filter = (typeof filters)[number]["value"];

export const parseFilter = (value: string | null): Filter =>
  filters.find((filter) => filter.value === value)?.value ?? "all";

const has = (api: Item, state: Schemas["CatalogAccessState"]) =>
  api.applications.some((item) => item.state === state);

const matches: Record<Filter, (api: Item) => boolean> = {
  all: () => true,
  granted: (api) => has(api, "granted"),
  pending: (api) => has(api, "pending"),
  requestable: (api) => api.requestable,
};

export function countByFilter(apis: Item[]) {
  return Object.fromEntries(
    filters.map(({ value }) => [value, apis.filter(matches[value]).length]),
  ) as Record<Filter, number>;
}

/** The APIs of a filter whose name or address has the search in it. */
export function selectApis(apis: Item[], filter: Filter, search: string) {
  const wanted = search.trim().toLowerCase();
  return apis.filter(
    (api) =>
      matches[filter](api) &&
      (!wanted ||
        api.name.includes(wanted) ||
        api.url.toLowerCase().includes(wanted)),
  );
}

/** What the button of a row says, from what the person already asked. */
export function requestLabel(api: Item) {
  if (api.applications.some(({ state }) => state !== "rejected")) {
    return "Request for another application";
  }
  return api.applications.length > 0 ? "Request again" : "Request access";
}
