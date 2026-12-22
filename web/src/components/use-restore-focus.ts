// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useRef, type MouseEvent } from "react";

/**
 * A dialog opened by a button that is not its `DialogTrigger` has nowhere to
 * give the focus back to when it closes: Radix leaves it on the page. Call
 * `remember` from the click that opens it, and give `onCloseAutoFocus` to the
 * `DialogContent`.
 */
export function useRestoreFocus() {
  const opener = useRef<HTMLElement | null>(null);
  return {
    remember: (event: MouseEvent<HTMLElement>) => {
      opener.current = event.currentTarget;
    },
    onCloseAutoFocus: (event: Event) => {
      event.preventDefault();
      opener.current?.focus();
    },
  };
}
