// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type FormEvent } from "react";

import type { Schemas } from "@/api/client";
import { refusalOfKey } from "@/apis/key-refusal";
import { useChangeExpiry } from "@/apis/use-access";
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
import { endOf, type Lifetime } from "@/consumers/expiry";
import { ExpiryField } from "@/consumers/expiry-field";
import { atMoment } from "@/hooks/dates";
import { ActionButton } from "@/session/action-button";
import type { Gate } from "@/session/permissions";

const day = 86_400_000;

function ExpiryForm({
  consumerName,
  item,
  onDone,
}: {
  consumerName: string;
  item: Schemas["Key"];
  onDone: () => void;
}) {
  const [opened] = useState(() => Date.now());
  const limit = item.expiresAt ? Date.parse(item.expiresAt) - 1 : undefined;
  const days = [1, 7, 30, 90].filter(
    (count) => limit === undefined || opened + count * day < limit,
  );
  const [value, setValue] = useState<Lifetime>({
    choice: days.length > 0 ? String(days.at(-1)) : "date",
    date: "",
  });
  const [problem, setProblem] = useState<string>();
  const change = useChangeExpiry();

  function submit(event: FormEvent) {
    event.preventDefault();
    if (change.isPending) {
      return;
    }
    const end = endOf(value, limit);
    setProblem(end.problem);
    if (end.expiresAt) {
      change.mutate(
        { consumerName, keyId: item.id, expiresAt: end.expiresAt },
        { onSuccess: onDone },
      );
    }
  }

  return (
    <form noValidate className="flex flex-col gap-4" onSubmit={submit}>
      <ExpiryField
        label="It stops working in"
        value={value}
        onChange={(next) => {
          setProblem(undefined);
          setValue(next);
        }}
        days={days}
        latest={limit}
        problem={problem}
        disabled={change.isPending}
        help="Once set, it cannot be postponed or taken away."
      />
      {change.isError && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {refusalOfKey(change.error, "note").message}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline">
            Cancel
          </Button>
        </DialogClose>
        <Button type="submit" disabled={change.isPending}>
          {change.isPending ? "Saving…" : "Set the expiry"}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Gives a Key an end, or an earlier one. */
export function ChangeExpiry({
  consumerName,
  item,
  action = "keys.revoke",
}: {
  consumerName: string;
  item: Schemas["Key"];
  action?: Gate | undefined;
}) {
  const [open, setOpen] = useState(false);
  const words = item.expiresAt ? "Expire sooner" : "Set expiry";
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton
          action={action}
          variant="outline"
          size="xs"
          aria-label={`${words}: key ${item.prefix} of ${consumerName}`}
        >
          {words}
        </ActionButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {words}: {item.prefix}…
          </DialogTitle>
          <DialogDescription>
            {item.expiresAt
              ? `It expires on ${atMoment(item.expiresAt)}. You can only choose an earlier moment.`
              : "It has no expiry now. From the moment you choose, no API accepts it any more."}
          </DialogDescription>
        </DialogHeader>
        <ExpiryForm
          consumerName={consumerName}
          item={item}
          onDone={() => setOpen(false)}
        />
      </DialogContent>
    </Dialog>
  );
}
