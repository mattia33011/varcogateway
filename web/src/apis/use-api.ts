// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import type { Schemas } from "@/api/client";
import { apiQuery } from "@/api/queries";
import {
  trustedFor,
  underWay,
  whenSettled,
  whileUnderWay,
} from "@/apis/use-api-list";
import { useOlderThan } from "@/hooks/use-older-than";

const catchingUp = (api: Schemas["Api"]) =>
  underWay(api) ||
  api.access.some(
    ({ status, keys }) =>
      ["waiting", "removing"].includes(status) ||
      keys.some((key) => key.status === "revoking"),
  );

/** One API, kept fresh, and whether it still is. */
export function useApi(apiName: string) {
  const query = useQuery({
    ...apiQuery(apiName),
    refetchInterval: ({ state }) => {
      if (!state.data) {
        return false;
      }
      return catchingUp(state.data) ? whileUnderWay : whenSettled;
    },
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, apiQuery(apiName).queryKey);
  return {
    api: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}
