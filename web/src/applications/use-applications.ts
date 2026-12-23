// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import { api, type Schemas } from "@/api/client";
import {
  catalogQuery,
  inTime,
  myApplicationsQuery,
  myRequestsQuery,
} from "@/api/queries";
import { rereadAfterWrite } from "@/api/reread";
import { trustedFor } from "@/apis/use-api-list";
import { useOlderThan } from "@/hooks/use-older-than";

/** Keys go from Waiting to Active in seconds: read often enough to see it. */
const readAgainEvery = 10_000;

/** The applications of the person, kept fresh, and whether they still are. */
export function useApplications() {
  const query = useQuery({
    ...myApplicationsQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => (state.data ? readAgainEvery : false),
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor + readAgainEvery);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, myApplicationsQuery.queryKey);
  return {
    applications: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}

type Request = Schemas["AccessRequest"];

/** What the person can still act on or read about: pending and rejected. */
export const isOpen = ({ state }: Request) =>
  state === "pending" || state === "rejected";

/** The requests of the person that are pending or rejected. */
export function useMyRequests() {
  const query = useQuery({
    ...myRequestsQuery,
    refetchInterval: ({ state }) => (state.data ? readAgainEvery : false),
    select: (items) => items.filter(isOpen),
  });
  const refetch = useAskAgain(query, myRequestsQuery.queryKey);
  return {
    requests: query.data,
    error: query.error ?? query.failureReason,
    refetch,
  };
}

/** Takes back a pending request. The decision is applied a moment later. */
export function useWithdrawRequest() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (requestId: string) =>
      inTime(new AbortController().signal, async (signal) => {
        await api.POST("/requests/{requestId}/withdraw", {
          params: { path: { requestId } },
          signal,
        });
      }),
    // Also after a failure: the request may have been decided meanwhile.
    onSettled: () =>
      void rereadAfterWrite(client, [
        { queryKey: myRequestsQuery.queryKey },
        { queryKey: myApplicationsQuery.queryKey },
        { queryKey: catalogQuery.queryKey },
      ]),
  });
}
