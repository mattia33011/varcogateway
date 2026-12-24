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
  | {
      kind: "add";
      apiName: string;
      name: string;
      expiresAt: string | undefined;
    }
  | {
      kind: "new";
      consumerName: string;
      note: string;
      environment: string | undefined;
      expiresAt: string | undefined;
    }
  | {
      kind: "replace";
      consumerName: string;
      keyId: string;
      note: string;
      /** For a Key that opened every environment. */
      environment: string | undefined;
      expiresAt: string | undefined;
      /** When the old one stops working, if not when it is revoked. */
      oldExpiresAt: string | undefined;
    };

/** Brings the expiry of a Key forward, or gives one to a Key without. */
export function useChangeExpiry() {
  const reread = useRereadAccess();
  return useMutation({
    mutationFn: ({
      consumerName,
      keyId,
      expiresAt,
    }: {
      consumerName: string;
      keyId: string;
      expiresAt: string;
    }) =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await api.PATCH("/consumers/{consumerName}/keys/{keyId}", {
            params: { path: { consumerName, keyId } },
            body: { expiresAt },
            signal,
          }),
        ),
      ),
    onSettled: () => void reread(),
  });
}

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
      inTime(new AbortController().signal, async (signal) => {
        const { expiresAt } = request;
        const end = expiresAt ? { expiresAt } : {};
        if (request.kind === "add") {
          return body(
            await api.POST("/apis/{apiName}/keys", {
              params: { path: { apiName: request.apiName } },
              body: { name: request.name, ...end },
              signal,
            }),
          );
        }
        const { consumerName, note, environment } = request;
        const wanted = {
          ...(note && { note }),
          ...(environment && { environment }),
          ...end,
        };
        if (request.kind === "new") {
          return body(
            await api.POST("/consumers/{consumerName}/keys", {
              params: { path: { consumerName } },
              body: wanted,
              signal,
            }),
          );
        }
        const { keyId, oldExpiresAt } = request;
        return body(
          await api.POST("/consumers/{consumerName}/keys/{keyId}/replace", {
            params: { path: { consumerName, keyId } },
            body: { ...wanted, ...(oldExpiresAt && { oldExpiresAt }) },
            signal,
          }),
        );
      }),
    // Nothing here gets the answer: only the lists are read again.
    onSettled: () => void reread(),
  });
}
