// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient, type QueryKey } from "@tanstack/react-query";

/**
 * What "Try again" does: asks now. Before a first answer, `refetch` alone does
 * nothing while the client waits to retry by itself: it only joins that wait,
 * of a second or more. So the wait is ended first.
 */
export function useAskAgain(
  query: { data: unknown; refetch: () => Promise<unknown> },
  queryKey: QueryKey,
) {
  const client = useQueryClient();
  return () => {
    if (query.data !== undefined) {
      void query.refetch();
      return;
    }
    void client
      .cancelQueries({ queryKey, exact: true })
      .then(() => query.refetch());
  };
}
