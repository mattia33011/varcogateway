// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";

/** Why a request failed, in words for who uses the panel. */
export function explain(error: Error) {
  if (error instanceof ApiError) {
    return error.message;
  }
  // What fetch throws when there is no answer, and what ends a late one.
  return error instanceof TypeError || error.name === "TimeoutError"
    ? "The server cannot be reached."
    : "The server gave an unexpected answer.";
}
