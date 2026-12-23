// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import type { Schemas } from "@/api/client";
import { apisQuery } from "@/api/queries";
import { stateOf } from "@/apis/list";
import { useOlderThan } from "@/hooks/use-older-than";

// Read again sooner while the cluster is catching up. A settled list is read
// again too: what works can stop working at any time.
export const whileUnderWay = 3_000;
export const whenSettled = 10_000;
/** Past this age, an answer no longer says that something works. */
export const trustedFor = 25_000;

export const underWay = (api: Schemas["ApiSummary"]) =>
  ["waiting", "withdrawing", "deleting", "unknown"].includes(stateOf(api)) ||
  api.previousAddress !== undefined;

/** The list of APIs, kept fresh, and whether it still is. */
export function useApiList() {
  const query = useQuery({
    ...apisQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => {
      if (!state.data) {
        return false;
      }
      return state.data.some(underWay) ? whileUnderWay : whenSettled;
    },
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, apisQuery.queryKey);
  return {
    apis: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}
