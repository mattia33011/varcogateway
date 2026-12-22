// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";
import { notAllowed } from "@/session/permissions";

/**
 * Why an API was not created, and whether it is the name that has to change. It
 * relies on the `code` of the problem.
 */
export function refusalOfName(error: Error): {
  field: boolean;
  message: string;
} {
  const problem = error instanceof ApiError ? error.problem : undefined;
  // No answer, or one that is not of the backend: the outcome is not known.
  if (!problem) {
    return {
      field: false,
      message: "There was no answer. Check the list before trying again.",
    };
  }
  switch (problem.code) {
    case "nameTaken":
      return { field: true, message: "An API with this name already exists." };
    case "resourceDeleting":
      return {
        field: true,
        message:
          "An API with this name is being deleted. The name can be used again once it is gone.",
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
