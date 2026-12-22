// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ComponentProps } from "react";
import { cn } from "cn";

import { focusRing, invalidRing } from "@/components/ui/focus";

/** The select of the browser, framed like the input. */
export function NativeSelect({
  className,
  ...props
}: ComponentProps<"select">) {
  return (
    <select
      className={cn(
        "h-control w-full min-w-0 rounded-md border border-input bg-field px-3 text-base disabled:cursor-not-allowed disabled:opacity-50 md:text-sm",
        focusRing,
        invalidRing,
        className,
      )}
      {...props}
    />
  );
}
