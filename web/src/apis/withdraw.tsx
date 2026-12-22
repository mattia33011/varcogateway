// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { WithdrawFlow } from "@/apis/use-withdraw-flow";
import { writeFailure } from "@/apis/writes";
import { Notice } from "@/components/box";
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
import { ActionButton } from "@/session/action-button";

/** Stops the exposure of a deployed API, after asking. */
export function WithdrawButton({
  api,
  flow,
}: {
  api: Schemas["Api"];
  flow: WithdrawFlow;
}) {
  const { withdraw, setAsking } = flow;
  const deleting = api.status === "deleting";
  return (
    <ActionButton
      action="apis.deploy"
      variant="outline"
      className="border-danger-button-border bg-transparent text-destructive hover:bg-danger-soft hover:text-destructive"
      disabled={!api.deployed || deleting || withdraw.isPending}
      reason={
        deleting
          ? "The API is being deleted."
          : withdraw.isPending
            ? "The API is being withdrawn."
            : !api.deployed
              ? "The API is not deployed: there is nothing to withdraw."
              : undefined
      }
      onClick={(event) => {
        flow.focus.remember(event);
        withdraw.reset();
        setAsking(true);
      }}
    >
      {withdraw.isPending ? "Withdrawing…" : "Withdraw"}
    </ActionButton>
  );
}

/** The question, and what went wrong after it. */
export function WithdrawDialog({
  api,
  flow,
}: {
  api: Schemas["Api"];
  flow: WithdrawFlow;
}) {
  const { withdraw, asking, setAsking } = flow;
  return (
    <>
      {withdraw.isError && (
        <Notice tone="error" role="alert" title="Withdraw failed">
          <p>{writeFailure(withdraw.error)}</p>
        </Notice>
      )}
      <Dialog open={asking} onOpenChange={setAsking}>
        <DialogContent onCloseAutoFocus={flow.focus.onCloseAutoFocus}>
          <DialogHeader>
            <DialogTitle>Withdraw this API?</DialogTitle>
            <DialogDescription>
              {api.url ?? api.name} stops answering: callers get a 404 once the
              cluster has caught up.
              {api.previousAddress &&
                " The previous address, which still answers, goes with it."}{" "}
              The draft, with its pending changes, and the Accesses stay. You
              can deploy the API again.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose asChild>
              <Button variant="outline">Cancel</Button>
            </DialogClose>
            {/* Withdrawing can be undone by deploying again: only Delete is red. */}
            <ActionButton
              action="apis.deploy"
              onClick={() => {
                setAsking(false);
                withdraw.mutate();
              }}
            >
              Withdraw
            </ActionButton>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
