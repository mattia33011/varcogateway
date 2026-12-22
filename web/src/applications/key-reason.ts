// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Application = Schemas["Application"];

/** Why a Key cannot be created now, or nothing when it can. */
export function createKeyReason(application: Application) {
  if (application.accesses.length === 0) {
    return "This application has no Access yet: a Key needs an approved request.";
  }
  if (application.keyCount >= application.keyLimit) {
    return `Key limit reached: ${application.keyCount} of ${application.keyLimit} Keys. Revoke one first; a Key being revoked does not count.`;
  }
  return undefined;
}
