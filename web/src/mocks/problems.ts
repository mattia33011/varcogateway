// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { HttpResponse } from "msw";

import type { Problem } from "@/api/client";
import { nameMaxLength, namePattern } from "@/api/name";

export function problem(
  status: number,
  code: Problem["code"],
  title: string,
  details?: Pick<Problem, "errors" | "blockers">,
) {
  return HttpResponse.json<Problem>(
    { status, code, title, ...details },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

export const unauthenticated = () =>
  problem(401, "unauthenticated", "A session is required.");

export const forbidden = () =>
  problem(403, "forbidden", "You do not have permission to do this.");

export const notFound = () =>
  problem(404, "notFound", "There is no such resource.");

export function checkName(
  name: string,
  taken: { name: string; deleting: boolean }[],
) {
  if (name.length > nameMaxLength || !namePattern.test(name)) {
    const message = "The name is not valid.";
    return problem(422, "validationFailed", message, {
      errors: [{ field: "name", message }],
    });
  }
  const holder = taken.find((item) => item.name === name);
  if (holder?.deleting) {
    return problem(409, "resourceDeleting", "The name is being deleted.");
  }
  return holder
    ? problem(409, "nameTaken", "The name is already taken.")
    : undefined;
}
