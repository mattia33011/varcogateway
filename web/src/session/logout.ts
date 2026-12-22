// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError } from "@/api/client";

/** Ends the current session. The route is outside the API of the contract. */
export async function logout() {
  const response = await globalThis.fetch(
    new URL("/auth/logout", window.location.origin),
    { method: "POST" },
  );
  // 401: there was no session left to end.
  if (!response.ok && response.status !== 401) {
    throw new ApiError(response.status);
  }
}
