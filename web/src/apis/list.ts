// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Api = Schemas["ApiSummary"];

/**
 * The pills of the list: the statuses of the design, and "Needs attention",
 * which is Waiting and Error together and stays reachable from before.
 */
export const filters = [
  { value: "all", label: "All" },
  { value: "ready", label: "Ready" },
  { value: "waiting", label: "Waiting" },
  { value: "error", label: "Error" },
  { value: "draft", label: "Draft" },
  { value: "attention", label: "Needs attention" },
] as const;
export type Filter = (typeof filters)[number]["value"];

/** "drafts" is the value of an older link: it means Draft. */
export const parseFilter = (value: string | null): Filter =>
  filters.find((filter) => filter.value === value)?.value ??
  (value === "drafts" ? "draft" : "all");

export type ApiState = Schemas["ApiStatus"] | "draft" | "unknown";

/** A deployed API without a status is not known to work. */
export const stateOf = (api: Api): ApiState =>
  api.status ?? (api.deployed ? "unknown" : "draft");

/** Anything under way or failed: every state except ready and a plain draft. */
export const needsAttention = (api: Api) =>
  !["ready", "draft"].includes(stateOf(api));

/** Host and path prefix, with an ellipsis for the half still missing. */
export function formatAddress(address: Schemas["Address"] | undefined) {
  const { host, pathPrefix } = address ?? {};
  return host || pathPrefix ? `${host || "…"}${pathPrefix || "/…"}` : undefined;
}

/**
 * The four groups an API falls into, each in exactly one. Under way (waiting,
 * withdrawing, deleting) and not known count as Waiting; a plain draft is Draft.
 */
export type Bucket = "ready" | "waiting" | "error" | "draft";

export function bucketOf(api: Api): Bucket {
  const state = stateOf(api);
  if (state === "ready" || state === "error" || state === "draft") {
    return state;
  }
  return "waiting";
}

const matches: Record<Filter, (api: Api) => boolean> = {
  all: () => true,
  ready: (api) => bucketOf(api) === "ready",
  waiting: (api) => bucketOf(api) === "waiting",
  error: (api) => bucketOf(api) === "error",
  // As before: whatever is not deployed, so an API being withdrawn is in both
  // Draft and Waiting.
  draft: (api) => !api.deployed,
  attention: needsAttention,
};

/** How many APIs each pill would show, before the search. */
export function countByFilter(apis: Api[]) {
  return Object.fromEntries(
    filters.map(({ value }) => [value, apis.filter(matches[value]).length]),
  ) as Record<Filter, number>;
}

/** `100 / s`, `600 / min`, nothing without a limit. */
export function formatRateLimit(limit: Schemas["RateLimit"] | undefined) {
  return limit
    ? `${limit.requests} / ${limit.unit === "second" ? "s" : "min"}`
    : undefined;
}

/** `namespace/Service:port`; without a namespace, the one of Varco is meant. */
export function formatBackend(backend: Schemas["Backend"] | undefined) {
  if (backend?.type === "service" && backend.service?.name) {
    const { namespace, name, port } = backend.service;
    return `${namespace ? `${namespace}/` : ""}${name}${port ? `:${port}` : ""}`;
  }
  if (backend?.type === "external" && backend.external?.host) {
    const { host, port } = backend.external;
    return `${host}${port ? `:${port}` : ""}`;
  }
  return undefined;
}

export function selectApis(apis: Api[], filter: Filter, search: string) {
  const wanted = search.trim().toLowerCase();
  return apis.filter(
    (api) =>
      matches[filter](api) &&
      [api.name, formatAddress(api.address) ?? ""].some((text) =>
        text.toLowerCase().includes(wanted),
      ),
  );
}
