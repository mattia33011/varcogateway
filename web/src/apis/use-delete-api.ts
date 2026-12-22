// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation } from "@tanstack/react-query";

import { api } from "@/api/client";
import { inTime } from "@/api/queries";
import { useWrites } from "@/apis/writes";

/**
 * Asks for an API to be deleted. The server answers 202 and removes the route,
 * the protection, the draft and the Accesses: the API stays, `deleting`, until
 * it is gone. Keys and Consumers are not touched.
 */
export function useDeleteApi(apiName: string) {
  const writes = useWrites(apiName);
  return useMutation({
    mutationFn: () =>
      inTime(new AbortController().signal, async (signal) => {
        await api.DELETE("/apis/{apiName}", {
          params: { path: { apiName } },
          signal,
        });
      }),
    // Also after a failure: the outcome may not be known.
    onSettled: () => void writes.reread(),
  });
}
