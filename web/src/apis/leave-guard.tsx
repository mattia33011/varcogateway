// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";
import { useBlocker } from "react-router";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { departure } from "@/session/departure";

/** Asks before unsaved edits are left behind. */
export function LeaveGuard({
  dirty,
  onDiscard,
}: {
  dirty: boolean;
  onDiscard: () => void;
}) {
  // Moving between the tabs of the page keeps the edits.
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      dirty && currentLocation.pathname !== nextLocation.pathname,
  );

  // Closing the tab or reloading: the browser asks in its own words.
  useEffect(() => {
    if (!dirty) {
      return;
    }
    departure.expected = false;
    const ask = (event: BeforeUnloadEvent) => {
      if (!departure.expected) {
        event.preventDefault();
      }
    };
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [dirty]);

  return (
    <Dialog
      open={blocker.state === "blocked"}
      onOpenChange={(open) => !open && blocker.reset?.()}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Leave without saving?</DialogTitle>
          <DialogDescription>
            Your edits to this API are not saved. Leaving discards them.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => blocker.reset?.()}>
            Stay
          </Button>
          <Button
            variant="destructive"
            onClick={() => {
              onDiscard();
              blocker.proceed?.();
            }}
          >
            Discard edits and leave
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
