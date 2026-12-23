// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import { api, body } from "@/api/client";
import { inTime } from "@/api/queries";
import { trustedFor, whileUnderWay } from "@/apis/use-api-list";
import { useOlderThan } from "@/hooks/use-older-than";
import { pendingCount } from "@/requests/list";
import { requestsQuery } from "@/requests/queries";
import { useCan } from "@/session/permissions";

/** How often the list is read again when no decision is waiting to be applied. */
const readAgainEvery = 30_000;

/** The requests, kept fresh, and whether they still are. */
export function useRequests(applying: (requestId: string) => boolean) {
  const query = useQuery({
    ...requestsQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => {
      if (!state.data) {
        return false;
      }
      const waiting = state.data.items.some(
        (item) =>
          item.state === "pending" && !item.statusReason && applying(item.id),
      );
      return waiting ? whileUnderWay : readAgainEvery;
    },
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor + readAgainEvery);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, requestsQuery.queryKey);
  return {
    items: query.data?.items,
    undecidable: query.data?.undecidable ?? 0,
    /** When the list was read: the moment the ages are told at. */
    readAt: query.dataUpdatedAt,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}

/**
 * For the menu: whether the person decides requests, and how many are pending.
 * Without the action nothing is asked, and without an answer there is no count.
 */
export function usePendingRequests() {
  const allowed = useCan("requests.decide");
  const query = useQuery({
    ...requestsQuery,
    enabled: allowed,
    refetchInterval: readAgainEvery,
    select: ({ items }) => pendingCount(items),
  });
  return { allowed, count: query.data };
}

export type Verb = "approve" | "reject";

/**
 * Approves or rejects a request. The server answers 202 and the request stays
 * `pending` until the controller has applied the decision.
 */
export function useDecide() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({
      requestId,
      verb,
      reason,
    }: {
      requestId: string;
      verb: Verb;
      reason?: string | undefined;
    }) =>
      inTime(new AbortController().signal, async (signal) => {
        const options = {
          params: { path: { requestId } },
          body: reason ? { reason } : {},
          signal,
        };
        return body(
          verb === "approve"
            ? await api.POST("/requests/{requestId}/approve", options)
            : await api.POST("/requests/{requestId}/reject", options),
        );
      }),
    // Also after a failure: the request may have been decided meanwhile.
    onSettled: () =>
      void client.invalidateQueries({ queryKey: requestsQuery.queryKey }),
  });
}
