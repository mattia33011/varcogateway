// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { StatusKind } from "@/components/status-mark";

/** Indented when it is whole JSON, and as it came otherwise. */
export function readable(
  text = "",
  contentType: string | undefined,
  cut = false,
) {
  if (cut || !contentType?.includes("json")) {
    return text;
  }
  try {
    return JSON.stringify(JSON.parse(text), null, 2);
  } catch {
    return text;
  }
}

export const kindOf = (status: number): StatusKind =>
  status < 400 ? "ready" : status < 500 ? "waiting" : "error";

/** The frame of a body or of headers. */
export const block =
  "overflow-auto rounded-lg border bg-code px-4 py-3 font-mono text-[12.5px] leading-relaxed outline-none focus-visible:ring-2 focus-visible:ring-ring";
