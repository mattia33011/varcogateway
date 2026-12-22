// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import {
  MutationCache,
  QueryCache,
  QueryClient,
  type QueryKey,
} from "@tanstack/react-query";

import { ApiError } from "@/api/client";
import { meQuery } from "@/api/queries";

/** Asking again does not change a refusal, or what is not implemented. */
export function mayPass(error: Error) {
  return !(
    error instanceof ApiError &&
    (error.status < 500 || error.status === 501)
  );
}

/** `onUnauthorized` hears of every request refused for want of a session. */
export function createQueryClient(onUnauthorized: () => void = () => {}) {
  function refused(error: Error, key?: QueryKey) {
    if (!(error instanceof ApiError)) {
      return;
    }
    if (error.status === 401) {
      onUnauthorized();
    } else if (error.status === 403 && key?.[0] !== meQuery.queryKey[0]) {
      // The permissions may have changed since they were read.
      void client.invalidateQueries({ queryKey: meQuery.queryKey });
    }
  }

  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (error, query) => refused(error, query.queryKey),
    }),
    mutationCache: new MutationCache({ onError: (error) => refused(error) }),
    defaultOptions: {
      queries: {
        staleTime: 5_000,
        retry: (failures, error) => failures < 2 && mayPass(error),
        // The backend can be near even when the browser says it is offline: a
        // request that fails is reported, instead of waiting without a word.
        networkMode: "always",
      },
      mutations: { networkMode: "always" },
    },
  });
  return client;
}
