// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ComponentProps } from "react";
import { cn } from "cn";
import { ChevronDownIcon } from "lucide-react";

import { focusRing, invalidRing } from "@/components/ui/focus";

/** The select of the browser, framed like the input, with its own arrow. */
export function NativeSelect({
  className,
  ...props
}: ComponentProps<"select">) {
  return (
    <span className={cn("relative block w-full min-w-0", className)}>
      <select
        className={cn(
          "h-control w-full appearance-none truncate rounded-md border border-input bg-field pr-9 pl-3 text-base disabled:cursor-not-allowed disabled:opacity-50 md:text-sm",
          focusRing,
          invalidRing,
        )}
        {...props}
      />
      <ChevronDownIcon
        aria-hidden
        className="pointer-events-none absolute top-1/2 right-3 size-4 -translate-y-1/2 text-text-3"
      />
    </span>
  );
}
