// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { explain } from "@/api/explain";
import { remedies } from "@/apis/remedies";

/**
 * Why a decision was not taken, in words and with what to do. It relies on the
 * `code` of the problem. `reread` says that the list was out of date and is
 * read again.
 */
export function refusalOfDecision(error: Error): {
  message: string;
  reread: boolean;
} {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      message: `${explain(error)} The decision may have been recorded: look at the list before trying again.`,
      reread: true,
    };
  }
  switch (problem.code) {
    case "alreadyDecided":
      return {
        message:
          "This request has already been decided: by someone else, or the person withdrew it. The list is read again and shows how it ended.",
        reread: true,
      };
    case "notFound":
      return {
        message:
          "This request no longer exists: it may have been removed, or its API is gone. The list is read again.",
        reread: true,
      };
    case "forbidden":
      return {
        message:
          "You cannot decide requests for this API. Your permissions may have changed: the list is read again.",
        reread: true,
      };
    case "nameInUse":
      return {
        message: `The name is taken. ${remedies.nameInUse}`,
        reread: true,
      };
    case "apiNotRequestable":
      return {
        message: `The approval cannot be applied. ${remedies.apiNotRequestable}`,
        reread: true,
      };
    case "validationFailed": {
      const found = problem.errors?.find(({ field }) => field === "reason");
      return { message: found?.message ?? error.message, reread: false };
    }
    default:
      return { message: error.message, reread: false };
  }
}
