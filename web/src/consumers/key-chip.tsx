// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";

import type { Schemas } from "@/api/client";

type Status = Schemas["Key"]["status"];

/** The chip of each state: the color is never the only sign, the words follow. */
const looks: Record<Status, string> = {
  active: "bg-primary-soft text-primary",
  waiting: "bg-warning-soft text-warning",
  error: "bg-danger-soft text-destructive",
  // Being revoked: struck through, the Key is going but still accepted.
  revoking: "bg-badge-public text-muted-foreground line-through",
  expired: "bg-badge-public text-muted-foreground line-through",
};

/** The prefix of a Key in the monospace font, tinted by its state. */
export function KeyChip({
  prefix,
  status,
}: {
  prefix: string;
  status: Status;
}) {
  return (
    <code
      data-key-status={status}
      className={cn(
        "rounded-sm px-2 py-0.5 font-mono text-xs whitespace-nowrap",
        looks[status],
      )}
    >
      {prefix}…
    </code>
  );
}

/** What a pending revocation means, in the words of the real behavior. */
export function RevokingNote() {
  return (
    <span className="text-xs text-muted-foreground">
      Revoking: confirmed once the Gateway refuses the key, about 12 seconds.
    </span>
  );
}
