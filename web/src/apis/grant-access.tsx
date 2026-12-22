// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { consumersQuery } from "@/api/queries";
import { useAccessChanges } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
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
import { NativeSelect } from "@/components/ui/native-select";
import { ActionButton } from "@/session/action-button";

// Mounted only while the dialog is open: it starts empty every time.
function GrantForm({
  api,
  onDone,
}: {
  api: Schemas["Api"];
  onDone: () => void;
}) {
  const id = useId();
  const consumers = useQuery(consumersQuery);
  const { grant } = useAccessChanges(api.name);
  const [chosen, setChosen] = useState("");
  const taken = new Set(api.access.map(({ consumerName }) => consumerName));
  const free = (consumers.data ?? []).filter(
    ({ name, deleting }) => !deleting && !taken.has(name),
  );

  if (consumers.error) {
    return (
      <div role="alert" className="flex flex-col items-start gap-2 text-[13px]">
        <p>The Consumers could not be read: {explain(consumers.error)}</p>
        <Button
          variant="outline"
          size="sm"
          onClick={() => void consumers.refetch()}
        >
          Try again
        </Button>
      </div>
    );
  }
  if (!consumers.data) {
    return <p role="status">Loading…</p>;
  }
  if (free.length === 0) {
    return (
      <>
        <p className="text-[13px] text-muted-foreground">
          Every Consumer already has an Access to this API. To create a new
          Consumer, use Add key.
        </p>
        <DialogFooter>
          <DialogClose asChild>
            <Button variant="outline">Close</Button>
          </DialogClose>
        </DialogFooter>
      </>
    );
  }
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(event) => {
        event.preventDefault();
        if (chosen && !grant.isPending) {
          grant.mutate(chosen, { onSuccess: onDone });
        }
      }}
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={id} className="text-[13px] font-medium">
          Consumer
        </label>
        <NativeSelect
          id={id}
          value={chosen}
          onChange={(event) => setChosen(event.target.value)}
          disabled={grant.isPending}
        >
          <option value="">Choose a Consumer</option>
          {free.map(({ name }) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </NativeSelect>
      </div>
      {grant.isError && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {accessFailure(grant.error)}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline">
            Cancel
          </Button>
        </DialogClose>
        <ActionButton
          action="apis.manageAccess"
          type="submit"
          disabled={!chosen || grant.isPending}
        >
          {grant.isPending ? "Granting…" : "Grant access"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/** Lets a Consumer that exists call this API. */
export function GrantAccess({ api }: { api: Schemas["Api"] }) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton action="apis.manageAccess" variant="outline" size="sm">
          Grant access
        </ActionButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Grant access</DialogTitle>
          <DialogDescription>
            The Consumer can call {api.name} with its keys. It takes effect
            without a deploy.
          </DialogDescription>
        </DialogHeader>
        <GrantForm api={api} onDone={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}
