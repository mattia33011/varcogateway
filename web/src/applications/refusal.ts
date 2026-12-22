// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { explain } from "@/api/explain";
import { notAllowed } from "@/session/permissions";

/** Why a Key was not revoked, in words that say what to do. */
export function revokeFailure(error: Error) {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return `${explain(error)} It is not known whether the Key was revoked: look at its state before trying again.`;
  }
  switch (problem.code) {
    case "notOwner":
      return "This application is not yours: it may have been assigned to someone else. The list is read again.";
    case "notFound":
      return "This Key or application no longer exists. The list is read again.";
    case "forbidden":
      return notAllowed;
    default:
      return error.message;
  }
}

/** Why a request was not withdrawn, in words that say what to do. */
export function withdrawFailure(error: Error) {
  const problem = error instanceof ApiError ? error.problem : undefined;
  if (!problem) {
    return `${explain(error)} It is not known whether the request was withdrawn: look at its state before trying again.`;
  }
  switch (problem.code) {
    case "alreadyDecided":
      return "This request was already decided, or is being withdrawn: nothing was changed. The list shows how it ended.";
    case "notOwner":
      return "This request is not yours, so you cannot withdraw it.";
    case "notFound":
      return "This request no longer exists. The list is read again.";
    case "forbidden":
      return notAllowed;
    default:
      return error.message;
  }
}
