// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useNavigate } from "react-router";

import type { Schemas } from "@/api/client";
import { useDeleteApi } from "@/apis/use-delete-api";
import { writeFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/session/action-button";

/**
 * Deletes an API, after asking and naming what follows, and after the name is
 * typed. The panel only asks: the server removes the API, its draft and its
 * Accesses, and the API stays `deleting` until that is done. Then the panel
 * leaves for the list.
 */
export function DeleteApi({
  api,
  gone,
}: {
  api: Schemas["Api"];
  /** The server no longer knows the API. */
  gone: boolean;
}) {
  const remove = useDeleteApi(api.name);
  const navigate = useNavigate();
  const [asking, setAsking] = useState(false);
  const [typed, setTyped] = useState("");
  const inputId = useId();
  // The dialog has no trigger of its own: the focus goes back to this button.
  const opener = useRef<HTMLButtonElement>(null);
  const deleting = api.status === "deleting";
  const accesses = api.access.map(({ consumerName }) => consumerName);

  // Asked for here and confirmed gone: nothing is left to look at.
  const left = gone && remove.isSuccess;
  useEffect(() => {
    if (left) {
      void navigate("/apis", { replace: true });
    }
  }, [left, navigate]);

  function close(open: boolean) {
    setAsking(open);
    if (!open) {
      setTyped("");
    }
  }

  function confirm(event: FormEvent) {
    event.preventDefault();
    if (typed !== api.name) {
      return;
    }
    close(false);
    remove.mutate();
  }

  return (
    <>
      <Box
        title="Delete"
        description={
          deleting
            ? "The API is being deleted. It stays in the list until the route, the protection and the Accesses are gone."
            : "Removes the API, its draft and its Accesses. Keys and Consumers stay."
        }
        footer={
          <ActionButton
            ref={opener}
            action="apis.delete"
            variant="destructive"
            size="sm"
            disabled={deleting || remove.isPending}
            reason={
              deleting || remove.isPending
                ? "The API is being deleted."
                : undefined
            }
            onClick={() => {
              remove.reset();
              setAsking(true);
            }}
          >
            {deleting || remove.isPending ? "Deleting…" : "Delete API"}
          </ActionButton>
        }
      />
      {(deleting || remove.isPending) && (
        <Notice tone="info" role="status">
          <p>
            {remove.isPending
              ? "Asking to delete the API…"
              : "Deleting the API: this page leaves for the list when it is gone."}
          </p>
        </Notice>
      )}
      {remove.isError && (
        <Notice tone="error" role="alert" title="Delete failed">
          <p>{writeFailure(remove.error)}</p>
        </Notice>
      )}
      <Dialog open={asking} onOpenChange={close}>
        <DialogContent
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            opener.current?.focus();
          }}
        >
          <form onSubmit={confirm} className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>Delete {api.name}?</DialogTitle>
              <DialogDescription className="rounded-lg border border-danger-border bg-danger-soft px-3 py-2.5 text-danger-body">
                {api.deployed ? `${api.url ?? api.name} stops answering. ` : ""}
                The API, its draft and its Accesses (
                {accesses.length === 0 ? "none" : accesses.join(", ")}) are
                removed. The Keys and the Consumers stay, but their Keys no
                longer open this API. This cannot be undone: a new API with this
                name starts empty.
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-1.5">
              <label htmlFor={inputId} className="text-[13px] font-medium">
                Type {api.name} to confirm
              </label>
              <Input
                id={inputId}
                value={typed}
                autoComplete="off"
                spellCheck={false}
                className="font-mono text-[13px]"
                onChange={(event) => setTyped(event.target.value)}
              />
            </div>
            <DialogFooter>
              <DialogClose asChild>
                <Button type="button" variant="outline">
                  Cancel
                </Button>
              </DialogClose>
              <ActionButton
                type="submit"
                action="apis.delete"
                variant="destructive"
                disabled={typed !== api.name}
              >
                Delete API
              </ActionButton>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
