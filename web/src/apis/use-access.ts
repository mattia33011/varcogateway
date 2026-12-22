// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";

import { api, body, type Schemas } from "@/api/client";
import {
  apisQuery,
  consumersQuery,
  inTime,
  myApplicationsQuery,
} from "@/api/queries";
import { rereadAfterWrite } from "@/api/reread";

/**
 * Reads again what a change of accesses or keys touches: the APIs, which list
 * them, and the Consumers, at once and in a short burst. Done also after a failure, as the outcome may be
 * unknown, and used by the writes that give back nothing to store.
 */
export function useRereadAccess() {
  const client = useQueryClient();
  return () =>
    rereadAfterWrite(client, [
      { queryKey: apisQuery.queryKey },
      { queryKey: consumersQuery.queryKey },
      // The applications of a Developer, who has none of the lists above.
      { queryKey: myApplicationsQuery.queryKey },
    ]);
}

/** Revokes a Key. It gives no body back. */
export function useRevokeKey() {
  const reread = useRereadAccess();
  return useMutation({
    mutationFn: ({
      consumerName,
      keyId,
    }: {
      consumerName: string;
      keyId: string;
    }) =>
      inTime(new AbortController().signal, async (signal) => {
        await api.DELETE("/consumers/{consumerName}/keys/{keyId}", {
          params: { path: { consumerName, keyId } },
          signal,
        });
      }),
    onSettled: () => void reread(),
  });
}

/** Grant and remove an Access, revoke a Key. None of them gives a body back. */
export function useAccessChanges(apiName: string) {
  const reread = useRereadAccess();
  const settled = { onSettled: () => void reread() };
  const grant = useMutation({
    mutationFn: (consumerName: string) =>
      inTime(new AbortController().signal, async (signal) => {
        await api.PUT("/apis/{apiName}/access/{consumerName}", {
          params: { path: { apiName, consumerName } },
          signal,
        });
      }),
    ...settled,
  });
  const removeAccess = useMutation({
    mutationFn: (consumerName: string) =>
      inTime(new AbortController().signal, async (signal) => {
        await api.DELETE("/apis/{apiName}/access/{consumerName}", {
          params: { path: { apiName, consumerName } },
          signal,
        });
      }),
    ...settled,
  });
  const revoke = useRevokeKey();
  return { grant, removeAccess, revoke };
}

export type KeyRequest =
  | { kind: "add"; apiName: string; name: string }
  | { kind: "new"; consumerName: string; note: string };

/**
 * Creates a Key. Its answer holds the value, shown once: it is not kept by the
 * cache (`gcTime: 0`), and whoever calls this takes it from the callback of
 * `mutate` and resets the mutation at once. The writes that settle it read the
 * lists again; none of them sees the answer.
 */
export function useIssueKey() {
  const reread = useRereadAccess();
  return useMutation({
    gcTime: 0,
    mutationFn: (request: KeyRequest): Promise<Schemas["KeyCreated"]> =>
      inTime(new AbortController().signal, async (signal) =>
        request.kind === "add"
          ? body(
              await api.POST("/apis/{apiName}/keys", {
                params: { path: { apiName: request.apiName } },
                body: { name: request.name },
                signal,
              }),
            )
          : body(
              await api.POST("/consumers/{consumerName}/keys", {
                params: { path: { consumerName: request.consumerName } },
                body: request.note ? { note: request.note } : {},
                signal,
              }),
            ),
      ),
    // Nothing here gets the answer: only the lists are read again.
    onSettled: () => void reread(),
  });
}
