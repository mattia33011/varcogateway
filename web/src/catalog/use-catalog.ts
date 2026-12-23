// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import { api, body, type Schemas } from "@/api/client";
import { catalogQuery, inTime } from "@/api/queries";
import { trustedFor } from "@/apis/use-api-list";
import { useOlderThan } from "@/hooks/use-older-than";

/** The list may be 30 seconds old on the server: no use asking more often. */
const readAgainEvery = 30_000;

/** The catalog, kept fresh, and whether it still is. */
export function useCatalog() {
  const query = useQuery({
    ...catalogQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => (state.data ? readAgainEvery : false),
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor + readAgainEvery);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, catalogQuery.queryKey);
  return {
    apis: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}

/** Asks for access to one API, for an application. */
export function useRequestAccess() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (request: Schemas["CreateRequest"]) =>
      inTime(new AbortController().signal, async (signal) =>
        body(await api.POST("/requests", { body: request, signal })),
      ),
    // Also after a failure: the API may have changed, or the request may exist.
    onSettled: () =>
      void client.invalidateQueries({ queryKey: catalogQuery.queryKey }),
  });
}
