// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { explain } from "@/api/explain";
import { notAllowed } from "@/session/permissions";

/**
 * Why a Consumer was not created, and whether it is the name that has to
 * change. It relies on the `code` of the problem and never repeats the name.
 */
export function refusalOfConsumer(error: Error): {
  field: boolean;
  message: string;
} {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      field: false,
      message: `${explain(error)} The Consumer may have been created: check the list before trying again.`,
    };
  }
  switch (problem.code) {
    case "nameTaken":
      return {
        field: true,
        message:
          "This name is not free: a Consumer has it, or an API or a key still cites it. A new Consumer would inherit what the old one was allowed, so a name that is still cited cannot be reused. Choose another name, or remove the Access or key that cites it.",
      };
    case "resourceDeleting":
      return {
        field: true,
        message:
          "A Consumer with this name is being deleted. The name can be used again once it is gone.",
      };
    case "validationFailed": {
      const found = problem.errors?.find((item) => item.field === "name");
      return found
        ? { field: true, message: found.message }
        : { field: false, message: error.message };
    }
    case "forbidden":
      return { field: false, message: notAllowed };
    default:
      return { field: false, message: error.message };
  }
}

/** Why a Consumer was not deleted, or that this is not known. */
export function deletionFailure(error: Error) {
  if (!(error instanceof ApiError && error.problem)) {
    return `${explain(error)} It is not known whether the deletion was asked for: check before trying again.`;
  }
  switch (error.problem.code) {
    case "forbidden":
      return notAllowed;
    case "notFound":
      return "This Consumer no longer exists.";
    default:
      return error.message;
  }
}

/**
 * Why the owner or the Key limit of a Consumer was not changed, and which
 * field has to change, if one.
 */
export function refusalOfUpdate(error: Error): {
  field: "owner" | "maxKeys" | undefined;
  message: string;
} {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      field: undefined,
      message: `${explain(error)} The change may have been made: check the Consumer before trying again.`,
    };
  }
  switch (problem.code) {
    case "validationFailed": {
      const found = problem.errors?.find(
        (item) => item.field === "owner" || item.field === "maxKeys",
      );
      return found
        ? { field: found.field as "owner" | "maxKeys", message: found.message }
        : { field: undefined, message: error.message };
    }
    case "notFound":
      return {
        field: undefined,
        message:
          "This Consumer no longer exists: it may have been deleted. Nothing was changed.",
      };
    case "resourceDeleting":
      return {
        field: undefined,
        message:
          "This Consumer is being deleted: its owner and its Key limit can no longer be changed.",
      };
    case "forbidden":
      return { field: undefined, message: notAllowed };
    default:
      return { field: undefined, message: error.message };
  }
}
