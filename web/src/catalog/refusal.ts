// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { explain } from "@/api/explain";
import { notAllowed } from "@/session/permissions";

export type Field = "application" | "reason";

/**
 * Why a request for access was not made, and the field that has to change, if
 * one does. It relies on the `code` of the problem, and says what to do.
 */
export function refusalOfRequest(error: Error): {
  field: Field | undefined;
  message: string;
} {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      field: undefined,
      message: `${explain(error)} The request may have been sent: look at the Your access column before trying again.`,
    };
  }
  switch (problem.code) {
    case "nameInUse":
      return {
        field: "application",
        message:
          "This application name is already in use by someone else, or is waiting for a decision on another request. Choose another name.",
      };
    case "duplicateRequest":
      return {
        field: undefined,
        message:
          "This application already has a request for this API, waiting for a decision or approved. Use another application name to ask for a different application.",
      };
    case "requestLimitReached":
      return {
        field: undefined,
        message:
          "You have reached the limit of requests waiting for a decision. Wait until one is decided before asking again.",
      };
    case "apiNotRequestable":
      return {
        field: undefined,
        message:
          "This API no longer takes requests for a Key: it may be public, or being retired. Close this window; the list shows why.",
      };
    case "notFound":
      return {
        field: undefined,
        message:
          "This API is no longer in your catalog. Close this window; the list is read again.",
      };
    case "validationFailed": {
      const found = problem.errors?.find(
        ({ field }) => field === "application" || field === "reason",
      );
      return found
        ? { field: found.field as Field, message: found.message }
        : { field: undefined, message: error.message };
    }
    case "forbidden":
      return { field: undefined, message: notAllowed };
    default:
      return { field: undefined, message: error.message };
  }
}
