// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { GateKind } from "@/components/gate";

type Api = Schemas["ApiSummary"];

export type ApiState = Schemas["ApiStatus"] | "draft" | "unknown";

/** A deployed API without a status is not known to work. */
export const stateOf = (api: Api): ApiState =>
  api.status ?? (api.deployed ? "unknown" : "draft");

/** What is live, or else what the draft says. */
export const shownSpec = (api: Schemas["Api"]) =>
  (api.deployed && api.deployedSpec) || api.draft;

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

/**
 * Stopped by Varco itself: requests got through without a Key, so the route was
 * taken away. During an address change the previous address may still answer.
 */
export const isStopped = (api: Api) =>
  api.status === "error" &&
  !api.previousAddress &&
  (api.reason?.code === "foreignPolicy" || api.reason?.code === "probeFailed");

const words: Record<ApiState, string> = {
  ready: "Ready",
  waiting: "Waiting",
  error: "Error",
  withdrawing: "Withdrawing",
  deleting: "Deleting",
  draft: "Draft",
  unknown: "Unknown",
};

const gates: Record<ApiState, GateKind> = {
  ready: "ready",
  waiting: "waiting",
  error: "error",
  withdrawing: "waiting",
  deleting: "waiting",
  draft: "draft",
  unknown: "draft",
};

/**
 * The state of an API as it is drawn and as it is said. From an outdated answer
 * a success is not repeated.
 */
export function lookOf(
  api: Api,
  outdated: boolean,
): { gate: GateKind; word: string } {
  const state = stateOf(api);
  if (state === "ready") {
    if (outdated) {
      return { gate: "draft", word: words.unknown };
    }
    return api.protection === "public"
      ? { gate: "public", word: "Public" }
      : { gate: "ready", word: words.ready };
  }
  const word = isStopped(api)
    ? "Stopped"
    : state === "waiting" && api.previousAddress
      ? "Moving"
      : words[state];
  return { gate: gates[state], word };
}

/**
 * What waits for a person, or for the cluster: an API in error, waiting or not
 * known, and a draft that something is in the way of. One that is going away was
 * already decided on.
 */
export const needsYou = (api: Api) =>
  ["error", "waiting", "unknown"].includes(stateOf(api)) ||
  (stateOf(api) === "draft" && api.warnings.length > 0);

/** Finds in the name, the address and the word of the state. */
export function selectApis(apis: Api[], search: string, outdated = false) {
  const wanted = search.trim().toLowerCase();
  return apis.filter((api) =>
    [
      api.name,
      formatAddress(api.address) ?? "",
      api.environment ?? "",
      lookOf(api, outdated).word,
    ].some((text) => text.toLowerCase().includes(wanted)),
  );
}
