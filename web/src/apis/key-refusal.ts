// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { notAllowed } from "@/session/permissions";

/**
 * Why a Key was not created, and whether it is the field that has to change.
 * It relies on the `code` of the problem and never repeats what was sent.
 */
export function refusalOfKey(
  error: Error,
  field: "name" | "note",
): { field: boolean; message: string } {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      field: false,
      message:
        "There was no answer. A key may have been created: check the Consumer before trying again. A key that nobody has seen can be revoked.",
    };
  }
  switch (problem.code) {
    case "nameTaken":
      return {
        field: true,
        message:
          "A Consumer with this name exists, or something still refers to it. To give an existing Consumer access, use Grant access.",
      };
    case "keyLimitReached":
      return {
        field: false,
        message:
          "This application is at its Key limit. Revoke a Key first: one that is being revoked does not count, so the new Key can be created before the old one is revoked.",
      };
    case "notOwner":
      return {
        field: false,
        message:
          "This application is not yours: it may have been assigned to someone else. The list is read again.",
      };
    case "resourceDeleting":
      return {
        field: field === "name",
        message:
          field === "name"
            ? "A Consumer with this name is being deleted. The name can be used again once it is gone."
            : "This Consumer or this API is being deleted: nothing can be added to it.",
      };
    case "validationFailed": {
      const found = problem.errors?.find((item) => item.field === field);
      const end = problem.errors?.find((item) =>
        /expiresAt$/i.test(item.field),
      );
      if (!found && end) {
        return { field: false, message: `Expiry: ${end.message}` };
      }
      return found
        ? { field: true, message: found.message }
        : { field: false, message: error.message };
    }
    case "keyReplaced":
      return {
        field: false,
        message: "This Key was replaced already: replace the newer one.",
      };
    case "notFound":
      return {
        field: false,
        message: "This API, Consumer or Key no longer exists.",
      };
    case "forbidden":
      return { field: false, message: notAllowed };
    default:
      return { field: false, message: error.message };
  }
}
