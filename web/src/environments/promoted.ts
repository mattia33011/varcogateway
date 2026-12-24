// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ApiError, type Schemas } from "@/api/client";
import { refusalOfName } from "@/apis/create-refusal";
import { changedFields, type Field, type FormValues } from "@/apis/spec-form";
import { writeFailure } from "@/apis/writes";

/** The settings that a promotion copies, as fields of the form. */
const promoted: Record<Schemas["PromotedField"], Field[]> = {
  pathPrefix: ["pathPrefix"],
  rewritePrefix: ["pathMode", "rewritePrefix"],
  protection: ["protection"],
  rateLimit: ["limitRequests", "limitUnit"],
  timeoutSeconds: ["timeoutSeconds"],
};
const copied = new Set(Object.values(promoted).flat());

/** What a promotion would change, out of everything that differs. */
export const promotedChanges = (from: FormValues, to: FormValues) =>
  changedFields(from, to).filter((field) => copied.has(field));

export const settings = (count: number) =>
  count === 1 ? "1 setting" : `${count} settings`;

export interface Refusal {
  field: "name" | "gateway" | "host" | undefined;
  message: string;
}

/** Why a promotion was not done, and which field has to change. */
export function refusalOfPromotion(error: Error): Refusal {
  const problem = error instanceof ApiError ? error.problem : undefined;
  switch (problem?.code) {
    case "nameTaken":
      return { field: "name", message: refusalOfName(error).message };
    case "resourceDeleting":
      return { field: "name", message: refusalOfName(error).message };
    case "revisionMismatch":
      return {
        field: undefined,
        message:
          "One of the two APIs changed before your request arrived, so nothing was written. Review what is shown now and try again.",
      };
    case "validationFailed":
      for (const field of ["name", "gateway", "host"] as const) {
        const found = problem.errors?.find((item) => item.field === field);
        if (found) {
          return { field, message: found.message };
        }
      }
  }
  return { field: undefined, message: writeFailure(error) };
}
