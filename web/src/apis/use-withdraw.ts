// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation } from "@tanstack/react-query";

import { api, body } from "@/api/client";
import { inTime } from "@/api/queries";
import { useWrites } from "@/apis/writes";

/**
 * Withdraw: the API stops being exposed, and keeps its draft and accesses. It
 * needs no revision: it removes `deployed` and nothing else.
 */
export function useWithdraw(apiName: string) {
  const writes = useWrites(apiName);
  return useMutation({
    mutationFn: () =>
      inTime(new AbortController().signal, async (signal) =>
        body(
          await api.POST("/apis/{apiName}/withdraw", {
            params: { path: { apiName } },
            signal,
          }),
        ),
      ),
    onSuccess: writes.store,
    // After a failure the state is not known: it is read again.
    onError: () => writes.reread(),
  });
}
