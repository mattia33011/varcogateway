// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type ComponentProps, type MouseEvent } from "react";
import { cn } from "cn";

import { Button } from "@/components/ui/button";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "@/components/ui/tooltip";

/**
 * A button that can be unavailable for a reason the person must be able to
 * read. With a `reason` the button is `aria-disabled`, not `disabled`: it keeps
 * the focus, so the keyboard reaches it, the reason is its accessible
 * description, and a tooltip shows the same text on hover and on focus. A click,
 * Enter or Space does nothing, and a submit button does not submit. Without a
 * `reason` it is the plain Button, and `disabled` is the native attribute.
 */
export function ReasonButton({
  reason,
  className,
  ...props
}: Omit<ComponentProps<typeof Button>, "asChild"> & {
  /** Why the button cannot be used now. Empty or missing: it can, or `disabled` is plain. */
  reason?: string | undefined;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  // One tree with or without a reason, so a button that gains or loses its
  // reason keeps its place, and the focus.
  // `disabled` is dropped with a reason: a disabled button leaves the tab order.
  const { disabled, ...rest } = props;
  void disabled;
  const refuse = (event: MouseEvent<HTMLButtonElement>) => {
    // Stops the click from following the button, such as a submit, and from
    // reaching a dialog trigger that wraps it.
    event.preventDefault();
  };
  return (
    <TooltipProvider>
      <Tooltip open={reason ? open : false} onOpenChange={setOpen}>
        <TooltipTrigger asChild>
          <Button
            {...(reason ? rest : props)}
            {...(reason && {
              "aria-disabled": true,
              // The tooltip describes it while it is open, which is its job.
              "aria-describedby": open
                ? props["aria-describedby"]
                : cn(id, props["aria-describedby"]),
              onClick: refuse,
            })}
            className={cn(
              reason &&
                "aria-disabled:cursor-not-allowed aria-disabled:opacity-50",
              className,
            )}
          />
        </TooltipTrigger>
        {reason && <TooltipContent>{reason}</TooltipContent>}
      </Tooltip>
      {reason && (
        <span id={id} hidden>
          {reason}
        </span>
      )}
    </TooltipProvider>
  );
}
