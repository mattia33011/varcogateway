// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type ReactNode } from "react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { ActionButton } from "@/session/action-button";
import type { Gate } from "@/session/permissions";

/**
 * A destructive action that is asked about first, naming what it affects. The
 * button that opens the question is the `children`.
 */
export function Confirm({
  action,
  title,
  description,
  confirm,
  label,
  disabled,
  quiet = false,
  onConfirm,
  children,
}: {
  action: Gate;
  title: string;
  description: ReactNode;
  /** The verb on the button that goes ahead. */
  confirm: string;
  /** Names the button that opens the question, for who cannot see around it. */
  label: string;
  disabled?: boolean;
  /** At the foot of a page: words in the danger color, without a frame. */
  quiet?: boolean;
  onConfirm: () => void;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton
          action={action}
          {...(quiet
            ? {
                variant: "ghost",
                className:
                  "-mr-4 md:-mr-[18px] text-destructive hover:bg-danger-soft hover:text-destructive",
              }
            : { variant: "outline", size: "xs" })}
          aria-label={label}
          disabled={disabled ?? false}
        >
          {children}
        </ActionButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="rounded-lg border border-danger-border bg-danger-soft px-3 py-2.5 text-danger-body">
            {description}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline">Cancel</Button>
          </DialogClose>
          <ActionButton
            action={action}
            variant="destructive"
            onClick={() => {
              setOpen(false);
              onConfirm();
            }}
          >
            {confirm}
          </ActionButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
