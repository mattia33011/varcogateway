// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cn } from "cn";

const tones = {
  neutral: "border-border bg-transparent text-text-2",
  pending: "border-transparent bg-primary-soft text-primary",
  caution: "border-transparent bg-warning-soft text-warning",
};

/** A short mark next to a name. */
export function Tag({
  tone,
  children,
}: {
  tone: keyof typeof tones;
  children: ReactNode;
}) {
  return (
    <span
      className={cn(
        "rounded-full border px-2 text-xs leading-5 whitespace-nowrap",
        tones[tone],
      )}
    >
      {children}
    </span>
  );
}

/** Protected and Public as the pills of the design. */
export function ProtectionBadge({
  protection,
}: {
  protection: "public" | "protected";
}) {
  const open = protection === "public";
  return (
    <span
      className={cn(
        "inline-block rounded-full px-2.5 py-1 text-xs font-semibold",
        open
          ? "bg-badge-public text-text-3"
          : "bg-badge-protected text-badge-protected-foreground",
      )}
    >
      {open ? "Public" : "Protected"}
    </span>
  );
}
