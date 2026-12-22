// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { queryOptions } from "@tanstack/react-query";

import { api, body } from "@/api/client";
import { inTime } from "@/api/queries";

/**
 * The requests the person can decide, in every state, and how many exist for
 * the APIs they cannot. Pending first is a matter of the screen, not of the
 * query: the counts of the pills need all of them.
 */
export const requestsQuery = queryOptions({
  queryKey: ["requests"],
  queryFn: (context) =>
    inTime(context.signal, async (signal) =>
      body(await api.GET("/requests", { signal })),
    ),
});
