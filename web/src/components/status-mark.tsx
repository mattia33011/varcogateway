// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cn } from "cn";

/**
 * The kinds of mark, from the design: the shape tells the state without the
 * color (a full dot, a hollow circle, a square, a dashed circle), and the
 * words are always next to it.
 */
const looks = {
  /** Ready, Active, Success: a full dot in the accent. */
  ready: { shape: "rounded-full bg-primary", text: "text-primary" },
  /** Waiting and changes under way: a hollow circle in the warning color. */
  waiting: {
    shape: "rounded-full border-2 border-warning",
    text: "text-warning",
  },
  /** Error, Failure: a small square in the danger color. */
  error: { shape: "rounded-[2px] bg-danger", text: "text-destructive" },
  /** Draft, unknown, nothing to say yet: a dashed grey circle. */
  draft: {
    shape: "rounded-full border-2 border-dashed border-muted-foreground",
    text: "text-text-3",
  },
} as const;

export type StatusKind = keyof typeof looks;

/** The one mark for a state, with its words; the mark itself is decorative. */
export function StatusMark({
  kind,
  children,
}: {
  kind: StatusKind;
  children: ReactNode;
}) {
  const look = looks[kind];
  return (
    <span
      className={cn(
        "flex items-center gap-2 text-[13px] font-medium",
        look.text,
      )}
    >
      <span
        aria-hidden
        data-status={kind}
        className={cn("size-2.5 shrink-0 box-border", look.shape)}
      />
      <span>{children}</span>
    </span>
  );
}
