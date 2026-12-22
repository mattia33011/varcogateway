// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

/** Where a caller reaches an API, and whether that is already so. */
export function callAddress(api: Schemas["Api"] | undefined) {
  if (!api) {
    return { address: "https://<address of the API>", deployed: true };
  }
  if (api.url) {
    return { address: api.url, deployed: true };
  }
  const { host, pathPrefix } = api.draft.address ?? {};
  return {
    address: host && pathPrefix ? `https://${host}${pathPrefix}` : undefined,
    deployed: false,
  };
}

/**
 * How a key is sent: the standard header, `Authorization: Bearer`. The text
 * holds the value: it exists only where the person is shown it.
 */
export function callExample(address: string | undefined, value: string) {
  return `curl "${address ?? "https://<address of the API>"}" \\\n  -H "Authorization: Bearer ${value}"`;
}
