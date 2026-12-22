// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Value = string | number | boolean | Value[] | { [key: string]: Value };

const plain = /^[A-Za-z0-9_/][A-Za-z0-9_./:-]*$/;
const reserved = /^(true|false|null|yes|no|on|off|~|[-+]?[0-9.]+)$/i;

const scalar = (value: string | number | boolean) =>
  typeof value === "string" && (!plain.test(value) || reserved.test(value))
    ? JSON.stringify(value)
    : String(value);

/** Block YAML with sorted keys, as the server writes it. */
function emit(value: Value, indent: string): string[] {
  if (Array.isArray(value)) {
    return value.flatMap((item) => {
      if (typeof item !== "object") {
        return [`${indent}- ${scalar(item)}`];
      }
      const [first = "", ...rest] = emit(item, `${indent}  `);
      return [`${indent}- ${first.trimStart()}`, ...rest];
    });
  }
  if (typeof value === "object") {
    return Object.entries(value)
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .flatMap(([key, item]) =>
        typeof item === "object"
          ? [`${indent}${key}:`, ...emit(item, `${indent}  `)]
          : [`${indent}${key}: ${scalar(item)}`],
      );
  }
  return [`${indent}${scalar(value)}`];
}

/**
 * The Api resource of an API, as the server serves it: the bookkeeping of who
 * wrote which field is left out, and so is anything secret. Only what the
 * resource holds is written, never the value or the hash of a Key.
 */
export function apiYaml(api: Schemas["Api"]) {
  const resource: Value = {
    apiVersion: "varcogateway.dev/v1alpha1",
    kind: "Api",
    metadata: {
      name: api.name,
      resourceVersion: api.draftRevision,
      ...(api.status === "deleting" && {
        deletionTimestamp: "2026-12-05T10:00:00Z",
      }),
    },
    spec: {
      draft: api.draft as Value,
      ...(api.deployedSpec && { deployed: api.deployedSpec as Value }),
      ...(api.access.length > 0 && {
        access: api.access.map(({ consumerName }) => ({ consumerName })),
      }),
    },
    status: {
      ...(api.status && { state: api.status }),
      ...(api.reason && { reason: { ...api.reason } as Value }),
      ...(api.previousAddress && {
        previousAddress: api.previousAddress as Value,
      }),
      ...(api.access.length > 0 && {
        access: api.access.map(({ consumerName, status, reason }) => ({
          consumerName,
          state: status,
          ...(reason && { reason: { ...reason } }),
        })),
      }),
    },
  };
  return `${emit(resource, "").join("\n")}\n`;
}
