// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { useAskAgain } from "@/api/ask-again";
import { api, body, type Schemas } from "@/api/client";
import { consumerQuery, consumersQuery, inTime } from "@/api/queries";
import { useRereadAccess } from "@/apis/use-access";
import { trustedFor, whenSettled, whileUnderWay } from "@/apis/use-api-list";
import { catchingUp } from "@/consumers/state";
import { useOlderThan } from "@/hooks/use-older-than";

/** The Consumers, kept fresh, and whether they still are. */
export function useConsumerList() {
  const query = useQuery({
    ...consumersQuery,
    // Not before a first answer: until then the person decides when to retry.
    refetchInterval: ({ state }) => {
      if (!state.data) {
        return false;
      }
      return state.data.some(catchingUp) ? whileUnderWay : whenSettled;
    },
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, consumersQuery.queryKey);
  return {
    consumers: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}

/** One Consumer, kept fresh, and whether it still is. */
export function useConsumer(consumerName: string) {
  const query = useQuery({
    ...consumerQuery(consumerName),
    refetchInterval: ({ state }) => {
      if (!state.data) {
        return false;
      }
      return catchingUp(state.data) ? whileUnderWay : whenSettled;
    },
  });
  const old = useOlderThan(query.dataUpdatedAt, trustedFor);
  const failed = query.isError || query.failureCount > 0;
  const refetch = useAskAgain(query, consumerQuery(consumerName).queryKey);
  return {
    consumer: query.data,
    error: query.error ?? query.failureReason,
    failed,
    outdated: failed || old,
    refetch,
  };
}

/** Creates a Consumer, which has only its name. */
export function useCreateConsumer() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (name: string) =>
      inTime(new AbortController().signal, async (signal) =>
        body(await api.POST("/consumers", { body: { name }, signal })),
      ),
    // Also after a failure: without an answer, the Consumer may exist.
    onSettled: () =>
      void client.invalidateQueries({ queryKey: consumersQuery.queryKey }),
  });
}

/**
 * Asks for a Consumer to be deleted. The server answers 202 and removes its
 * Keys and Accesses: the Consumer stays, `deleting`, until it is gone.
 */
export function useDeleteConsumer(consumerName: string) {
  const reread = useRereadAccess();
  return useMutation({
    mutationFn: () =>
      inTime(new AbortController().signal, async (signal) => {
        await api.DELETE("/consumers/{consumerName}", {
          params: { path: { consumerName } },
          signal,
        });
      }),
    // Also after a failure: the outcome may not be known.
    onSettled: () => void reread(),
  });
}

/**
 * Changes the owner and the Key limit of a Consumer. Only what is given
 * changes; `null` takes the value away. The answer is the Consumer, stored at
 * once so that the screen does not wait for the next reading.
 */
export function useUpdateConsumer(consumerName: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (change: Schemas["ConsumerUpdate"]) =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await api.PATCH("/consumers/{consumerName}", {
            params: { path: { consumerName } },
            body: change,
            signal,
          }),
        ),
      ),
    onSuccess: (updated) => {
      client.setQueryData(consumerQuery(consumerName).queryKey, updated);
      client.setQueryData(
        consumersQuery.queryKey,
        (list: Schemas["Consumer"][] | undefined) =>
          list?.map((item) => (item.name === updated.name ? updated : item)),
      );
    },
    // Also after a failure: without an answer, the change may have happened.
    onSettled: () =>
      void client.invalidateQueries({ queryKey: consumersQuery.queryKey }),
  });
}
