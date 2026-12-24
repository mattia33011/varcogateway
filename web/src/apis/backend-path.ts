// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

const bare = (path: string) => path.replace(/\/$/, "");

/** What follows the path prefix in the example requests. */
const rest = "/example";

/**
 * The path the Backend receives for a request to the prefix followed by `after`,
 * as backendPath of internal/httpapi/testrequest.go works it out.
 */
export function receivedPath(
  prefix: string,
  rewrite: string | undefined,
  after: string,
) {
  return rewrite ? bare(rewrite) + after || "/" : bare(prefix) + after || "/";
}

/** The path of an example request, as it is sent and as the Backend gets it. */
export const examplePaths = (prefix: string, rewrite: string | undefined) => ({
  sent: receivedPath(prefix, undefined, rest),
  received: receivedPath(prefix, rewrite, rest),
});
