// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ComponentProps } from "react";

import { ReasonButton } from "@/components/reason-button";
import { notAllowed, useCan, type Gate } from "@/session/permissions";

/**
 * A button for an action of the contract, unavailable for who may not do it:
 * it stays focusable and says why, see `ReasonButton`. For other controls,
 * such as the fields of a form, use `useCan`.
 *
 * `disabled` holds the button back for another reason. Give a `reason` to make
 * it readable as well; without one it is a plain disabled button.
 */
export function ActionButton({
  action,
  disabled,
  reason,
  ...props
}: Omit<ComponentProps<typeof ReasonButton>, "asChild" | "title"> & {
  action: Gate;
}) {
  const allowed = useCan(action);
  return (
    <ReasonButton
      {...props}
      disabled={disabled ?? false}
      reason={allowed ? (disabled ? reason : undefined) : notAllowed}
    />
  );
}
