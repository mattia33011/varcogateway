// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import createClient, { type Middleware } from "openapi-fetch";

import type { components, paths } from "@/api/schema.gen";

export type Schemas = components["schemas"];
export type Problem = Schemas["Problem"];

/** An answer of the API that is not a success. */
export class ApiError extends Error {
  readonly status: number;
  /** Absent when the answer is not a problem document, as from a proxy. */
  readonly problem: Problem | undefined;

  constructor(status: number, problem?: Problem) {
    super(problem?.detail || problem?.title || `Request failed (${status}).`);
    this.name = "ApiError";
    this.status = status;
    this.problem = problem;
  }
}

async function readProblem(response: Response): Promise<Problem | undefined> {
  if (!response.headers.get("content-type")?.includes("json")) {
    return undefined;
  }
  try {
    return (await response.json()) as Problem;
  } catch {
    return undefined;
  }
}

// Every failure is thrown, so that queries and mutations report it as an error.
const throwOnError: Middleware = {
  async onResponse({ response }) {
    if (!response.ok) {
      throw new ApiError(response.status, await readProblem(response));
    }
  },
};

export const api = createClient<paths>({
  // The panel and the API share one origin. The address is absolute because
  // outside a browser there is nothing to resolve a relative one against.
  baseUrl: new URL("/api/v1", window.location.origin).href,
  // Looked up on every call, so that tests can intercept it.
  fetch: (request) => globalThis.fetch(request),
});
api.use(throwOnError);

/** The body of a successful answer that has one. */
export function body<T>({ data }: { data?: T }): T {
  if (data === undefined) {
    throw new Error("The answer has no body.");
  }
  return data;
}
