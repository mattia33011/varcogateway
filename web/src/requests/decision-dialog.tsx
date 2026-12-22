// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";

import type { Schemas } from "@/api/client";
import { refusalOfDecision } from "@/requests/refusal";
import { useDecide, type Verb } from "@/requests/use-requests";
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
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/session/action-button";

export const reasonMaxLength = 500;

export type Decision = { request: Schemas["AccessRequest"]; verb: Verb };

// Mounted only while the dialog is open: it starts empty every time.
function DecisionForm({
  decision: { request, verb },
  onDecided,
}: {
  decision: Decision;
  onDecided: () => void;
}) {
  const id = useId();
  const [reason, setReason] = useState("");
  const [failure, setFailure] = useState<string>();
  const decide = useDecide();
  const approving = verb === "approve";
  const tooLong = reason.length > reasonMaxLength;

  function submit() {
    if (decide.isPending || tooLong) {
      return;
    }
    setFailure(undefined);
    decide.mutate(
      { requestId: request.id, verb, reason: reason.trim() },
      {
        onSuccess: onDecided,
        onError: (error) => setFailure(refusalOfDecision(error).message),
      },
    );
  }

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={`${id}-reason`} className="text-[13px] font-medium">
          Reason{" "}
          <span className="font-normal text-muted-foreground">(optional)</span>
        </label>
        <Textarea
          id={`${id}-reason`}
          value={reason}
          onChange={(event) => setReason(event.target.value)}
          aria-invalid={tooLong ? true : undefined}
          aria-describedby={`${id}-help${tooLong ? ` ${id}-error` : ""}`}
        />
        {tooLong && (
          <p
            id={`${id}-error`}
            role="alert"
            className="text-[13px] text-destructive"
          >
            Use at most {reasonMaxLength} characters.
          </p>
        )}
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          The person reads it next to the decision.{" "}
          <span className="tabular-nums">
            {reason.length} / {reasonMaxLength}
          </span>
        </p>
      </div>
      {failure && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {failure}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline">
            Cancel
          </Button>
        </DialogClose>
        <ActionButton
          type="submit"
          action="requests.decide"
          variant={approving ? "default" : "destructive"}
          disabled={decide.isPending}
        >
          {decide.isPending
            ? approving
              ? "Approving…"
              : "Rejecting…"
            : approving
              ? "Approve"
              : "Reject"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/**
 * The question before a decision, with the optional reason. It belongs to the
 * page, not to the row: a row that leaves the list while the question is open
 * does not take the question, and its answer, with it.
 */
export function DecisionDialog({
  decision,
  onClose,
  onDecided,
  onCloseAutoFocus,
}: {
  decision: Decision | undefined;
  onClose: () => void;
  onDecided: (decision: Decision) => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  // Kept while the dialog closes, so that its words do not change under it.
  const [shown, setShown] = useState(decision);
  if (decision && decision !== shown) {
    setShown(decision);
  }
  const current = decision ?? shown;
  const approving = current?.verb === "approve";
  return (
    <Dialog
      open={decision !== undefined}
      onOpenChange={(open) => !open && onClose()}
    >
      <DialogContent onCloseAutoFocus={onCloseAutoFocus}>
        {current && (
          <>
            <DialogHeader>
              <DialogTitle>
                {approving ? "Approve" : "Reject"} {current.request.application}{" "}
                on {current.request.apiName}?
              </DialogTitle>
              <DialogDescription>
                {approving ? (
                  <>
                    <span className="font-mono break-all">
                      {current.request.requester}
                    </span>{" "}
                    gets the application{" "}
                    <span className="font-mono">
                      {current.request.application}
                    </span>{" "}
                    with access to{" "}
                    <span className="font-mono">{current.request.apiName}</span>
                    , and can create Keys for it. The controller applies the
                    decision in a few seconds.
                  </>
                ) : (
                  <>
                    <span className="font-mono break-all">
                      {current.request.requester}
                    </span>{" "}
                    does not get access to{" "}
                    <span className="font-mono">{current.request.apiName}</span>{" "}
                    with{" "}
                    <span className="font-mono">
                      {current.request.application}
                    </span>
                    . They can ask again. The controller closes the request in a
                    few seconds.
                  </>
                )}
              </DialogDescription>
            </DialogHeader>
            <DecisionForm
              decision={current}
              onDecided={() => onDecided(current)}
            />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
