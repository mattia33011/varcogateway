// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { api, body, type Schemas } from "@/api/client";

export const meQuery = queryOptions({
  queryKey: ["me"],
  queryFn: async ({ signal }) => body(await api.GET("/me", { signal })),
});

/** How long an answer is waited for, before it counts as a failure. */
const answerWithin = 10_000;

/** Ends with the query that asks, or when the answer is too late. */
function withDeadline(signal: AbortSignal, within: number) {
  const controller = new AbortController();
  const timer = setTimeout(
    () => controller.abort(new DOMException("Too late.", "TimeoutError")),
    within,
  );
  signal.addEventListener("abort", () => controller.abort(signal.reason));
  return { signal: controller.signal, done: () => clearTimeout(timer) };
}

/** For `queryFn`: gives up on an answer that does not come. */
export async function inTime<T>(
  signal: AbortSignal,
  ask: (signal: AbortSignal) => Promise<T>,
  within = answerWithin,
) {
  const request = withDeadline(signal, within);
  try {
    return await ask(request.signal);
  } finally {
    request.done();
  }
}

export const apisQuery = queryOptions({
  queryKey: ["apis"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) => body(await api.GET("/apis", { signal })).items,
    ),
});

/** One API. Its key starts with the one of the list: both go stale together. */
export const apiQuery = (apiName: string) =>
  queryOptions({
    queryKey: [...apisQuery.queryKey, apiName],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}", {
            params: { path: { apiName } },
            signal,
          }),
        ),
      ),
  });

/**
 * The Api resource of an API as YAML, as the server serves it. The key holds
 * what makes the text change, so that a change of the API reads it again.
 */
export const apiYamlQuery = (apiName: string, version: string) =>
  queryOptions({
    queryKey: [...apiQuery(apiName).queryKey, "yaml", version],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}/yaml", {
            params: { path: { apiName } },
            parseAs: "text",
            signal,
          }),
        ),
      ),
  });

/** What to know before deploying the draft of this revision. */
export const deployNotesQuery = (apiName: string, draftRevision: string) =>
  queryOptions({
    queryKey: [...apiQuery(apiName).queryKey, "deploy-notes", draftRevision],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}/deploy-notes", {
            params: { path: { apiName } },
            signal,
          }),
        ),
      ),
  });

/**
 * The traffic of a deployed API. Not under the key of the API: a write has not
 * changed it.
 */
export const trafficQuery = (
  apiName: string,
  period: Schemas["TrafficPeriod"],
) =>
  queryOptions({
    queryKey: ["traffic", apiName, period],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}/traffic", {
            params: { path: { apiName }, query: { period } },
            signal,
          }),
        ),
      ),
  });

export const recordingsKey = ["recordings"] as const;

/** The calls recorded of an API, without headers and bodies. */
export const recordingQuery = (apiName: string) =>
  queryOptions({
    queryKey: [...recordingsKey, apiName],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}/recording", {
            params: { path: { apiName } },
            signal,
          }),
        ),
      ),
  });

/** One recorded call. It never changes, so it is not under the key of the list. */
export const recordedCallQuery = (apiName: string, callId: number) =>
  queryOptions({
    queryKey: ["recorded-call", apiName, callId],
    staleTime: Infinity,
    gcTime: 0,
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/apis/{apiName}/recording/calls/{callId}", {
            params: { path: { apiName, callId } },
            signal,
          }),
        ),
      ),
  });

export const gatewaysQuery = queryOptions({
  queryKey: ["gateways"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) => body(await api.GET("/gateways", { signal })).items,
    ),
  // Nothing announces a change of a Gateway, such as one more replica.
  refetchInterval: ({ state }) => (state.data ? 30_000 : false),
});

export const backendServicesQuery = queryOptions({
  queryKey: ["backend-services"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) =>
        body(await api.GET("/backend-services", { signal })).items,
    ),
});

/** The catalog of a Developer: the deployed APIs the person sees. */
export const catalogQuery = queryOptions({
  queryKey: ["catalog"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) => body(await api.GET("/catalog", { signal })).items,
    ),
});

export const consumersQuery = queryOptions({
  queryKey: ["consumers"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) => body(await api.GET("/consumers", { signal })).items,
    ),
});

/** One Consumer. Its key starts with the one of the list: both go stale together. */
export const consumerQuery = (consumerName: string) =>
  queryOptions({
    queryKey: [...consumersQuery.queryKey, consumerName],
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/consumers/{consumerName}", {
            params: { path: { consumerName } },
            signal,
          }),
        ),
      ),
  });

/** Entries per page: the default of the contract. */
export const historyPageSize = 50;

export type HistoryFilter = {
  resourceType?: Schemas["ResourceType"] | undefined;
  resourceName?: string | undefined;
};

/** The history, newest first, a page at a time. */
export const historyQuery = (filter: HistoryFilter) =>
  infiniteQueryOptions({
    queryKey: ["history", filter],
    initialPageParam: undefined as string | undefined,
    queryFn: (context) =>
      inTime(context.signal, async (signal) =>
        body(
          await api.GET("/history", {
            params: {
              query: {
                limit: historyPageSize,
                ...(context.pageParam && { cursor: context.pageParam }),
                ...(filter.resourceType && {
                  resourceType: filter.resourceType,
                }),
                ...(filter.resourceName && {
                  resourceName: filter.resourceName,
                }),
              },
            },
            signal,
          }),
        ),
      ),
    getNextPageParam: (page) => page.nextCursor,
  });

/** The applications of the person, with their Accesses and Keys (no values). */
export const myApplicationsQuery = queryOptions({
  queryKey: ["my-applications"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) =>
        body(await api.GET("/me/applications", { signal })).items,
    ),
});

/** The requests of the person, in every state, newest first. */
export const myRequestsQuery = queryOptions({
  queryKey: ["requests"],
  queryFn: (context) =>
    inTime(
      context.signal,
      async (signal) => body(await api.GET("/requests", { signal })).items,
    ),
});

/** Cached GitHub Release notes of Varco, newest first (Operators only). */
export const releasesQuery = queryOptions({
  queryKey: ["releases"],
  queryFn: (context) =>
    inTime(context.signal, async (signal) =>
      body(await api.GET("/releases", { signal })),
    ),
});

/** Asks the server to re-check ghcr.io and GitHub Releases (1-minute cooldown). */
export async function checkForUpdates(signal?: AbortSignal) {
  return inTime(signal ?? new AbortController().signal, async (inner) =>
    body(
      await api.GET("/releases", {
        params: { query: { refresh: true } },
        signal: inner,
      }),
    ),
  );
}
