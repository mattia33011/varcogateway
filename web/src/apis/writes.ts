// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";

import { ApiError, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { apiQuery, apisQuery } from "@/api/queries";
import { rereadAfterWrite } from "@/api/reread";
import { notAllowed } from "@/session/permissions";

/** What to do with the answer to a write, or with its failure. */
export function useWrites(apiName: string) {
  const client = useQueryClient();
  const { queryKey } = apiQuery(apiName);
  const listFilter = { queryKey: apisQuery.queryKey, exact: true };
  const apiFilter = { queryKey, exact: true };
  return {
    store: async (api: Schemas["Api"]) => {
      // A reading under way may still bring what was there before the write.
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData(queryKey, api);
      // The answer is the API as it is now: only the list is read at once.
      void rereadAfterWrite(client, [listFilter, apiFilter], [listFilter]);
    },
    /** After a failure the state is not known: it is read again. */
    reread: () => rereadAfterWrite(client, [listFilter, apiFilter]),
  };
}

export const problemCode = (error: Error | null) =>
  error instanceof ApiError ? error.problem?.code : undefined;

/** Why a write was not done, or that this is not known. */
export function writeFailure(error: Error) {
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!(error instanceof ApiError && error.problem)) {
    return `${explain(error)} It is not known whether the change was made: check before trying again.`;
  }
  switch (error.problem.code) {
    case "forbidden":
      return notAllowed;
    case "resourceDeleting":
      return "This API is being deleted: it cannot be changed any more.";
    case "notDeployed":
      return "The API is not deployed any more.";
    case "notFound":
      return "This API no longer exists.";
    default:
      return error.message;
  }
}

/** Why a change of an Access or a Key was not done, or that this is not known. */
export function accessFailure(error: Error) {
  switch (problemCode(error)) {
    case "notFound":
      return "This Access, Key or Consumer no longer exists: it may have been removed meanwhile. The list is read again.";
    case "resourceDeleting":
      return "The API or the Consumer is being deleted: this cannot be changed any more.";
    default:
      return writeFailure(error);
  }
}
