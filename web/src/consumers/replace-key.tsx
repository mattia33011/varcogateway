// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useRef, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { z } from "zod";

import type { Schemas } from "@/api/client";
import { noteSchema } from "@/apis/key-note";
import { refusalOfKey } from "@/apis/key-refusal";
import { ShownKey } from "@/apis/shown-key";
import { useIssueKey } from "@/apis/use-access";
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
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import {
  dayChoices,
  endOf,
  lifetimeOf,
  maxEnd,
  proposedLifetime,
  useMaxLifetime,
} from "@/consumers/expiry";
import { ExpiryField } from "@/consumers/expiry-field";
import { EnvironmentField } from "@/environments/environment-field";
import { useEnvironments } from "@/environments/use-environments";
import { atMoment } from "@/hooks/dates";
import { ActionButton } from "@/session/action-button";
import { useCan, type Gate } from "@/session/permissions";

type Key = Schemas["Key"] | Schemas["DeveloperKey"];

/** What a Key is for when it is made: the API, or those of its Consumer. */
export interface KeyPlace {
  api?: Schemas["Api"] | undefined;
  apiNames?: string[] | undefined;
}

function ReplaceForm({
  item,
  owner,
  pending,
  failure,
  onSubmit,
}: {
  item: Key;
  owner: boolean;
  pending: boolean;
  failure: { field: boolean; message: string } | undefined;
  onSubmit: (wanted: {
    note: string;
    environment: string | undefined;
    expiresAt: string | undefined;
    oldExpiresAt: string | undefined;
  }) => void;
}) {
  const id = useId();
  const maxDays = useMaxLifetime();
  const [lifetime, setLifetime] = useState(() =>
    proposedLifetime(item, maxDays),
  );
  const [problem, setProblem] = useState<string>();
  const [oldEnd, setOldEnd] = useState("");
  const environments = useEnvironments();
  const [environment, setEnvironment] = useState("");
  // The end of the old Key is a revocation, only later.
  const mayEnd = useCan(owner ? "owner" : "keys.revoke");
  const expired = item.status === "expired";
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(z.object({ note: noteSchema })),
    defaultValues: { note: item.note ?? "" },
  });
  const noteError =
    errors.note?.message ?? (failure?.field ? failure.message : undefined);

  const submit = handleSubmit(({ note }) => {
    const end = endOf(lifetime, maxEnd(maxDays));
    setProblem(end.problem);
    if (!end.problem) {
      onSubmit({
        note,
        environment: environment || undefined,
        expiresAt: end.expiresAt,
        oldExpiresAt: oldEnd
          ? endOf({ choice: oldEnd, date: "" }).expiresAt
          : undefined,
      });
    }
  });

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => void submit(event)}
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={`${id}-note`} className="text-[13px] font-medium">
          Note of the new Key (optional)
        </label>
        <Input
          id={`${id}-note`}
          {...register("note")}
          autoComplete="off"
          disabled={pending}
          aria-invalid={noteError ? true : undefined}
          aria-describedby={noteError ? `${id}-note-error` : undefined}
        />
        {noteError && (
          <p
            id={`${id}-note-error`}
            role="alert"
            className="text-[13px] text-destructive"
          >
            {noteError}
          </p>
        )}
      </div>
      {environments.length > 0 && !item.environment && (
        <EnvironmentField
          environments={environments}
          value={environment}
          onChange={setEnvironment}
          empty="All environments, as now"
          disabled={pending}
        />
      )}
      <ExpiryField
        label="Expiry of the new Key"
        value={lifetime}
        onChange={(next) => {
          setProblem(undefined);
          setLifetime(next);
        }}
        days={dayChoices(maxDays, lifetimeOf(item))}
        none={maxDays ? undefined : "No expiry"}
        latest={maxEnd(maxDays)}
        problem={problem}
        disabled={pending}
        help={maxDays ? `A Key lasts ${maxDays} days at most here.` : undefined}
      />
      {!expired && (
        <div className="flex flex-col gap-1.5">
          <label htmlFor={`${id}-old`} className="text-[13px] font-medium">
            The old Key works
          </label>
          <NativeSelect
            id={`${id}-old`}
            value={oldEnd}
            disabled={pending || !mayEnd}
            aria-describedby={`${id}-old-help`}
            onChange={(event) => setOldEnd(event.target.value)}
          >
            <option value="">Until I revoke it</option>
            <option value="1">For 1 more day</option>
            <option value="7">For 7 more days</option>
            <option value="30">For 30 more days</option>
          </NativeSelect>
          <p
            id={`${id}-old-help`}
            className="text-[13px] text-pretty text-muted-foreground"
          >
            {item.expiresAt &&
              `In any case not after ${atMoment(item.expiresAt)}, when it expires. `}
            Varco cannot see whether this Key is still used. Check that the
            application has moved before you revoke it.
          </p>
        </div>
      )}
      {failure && !failure.field && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {failure.message}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline" disabled={pending}>
            Cancel
          </Button>
        </DialogClose>
        <Button type="submit" disabled={pending}>
          {pending ? "Creating…" : "Create the new Key"}
        </Button>
      </DialogFooter>
    </form>
  );
}

/**
 * Makes a new Key in the place of one, which goes on working meanwhile. The row
 * says that it was replaced as soon as it is: the window must stay, or the value
 * would be lost before anybody has read it.
 */
export function ReplaceKey({
  consumerName,
  item,
  offered,
  place,
  action = "keys.create",
  held,
}: {
  consumerName: string;
  item: Key;
  /** This Key can still be replaced. */
  offered: boolean;
  place: KeyPlace;
  action?: Gate | undefined;
  /** Why it cannot be replaced now. */
  held?: string | undefined;
}) {
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<Schemas["KeyCreated"]>();
  const issue = useIssueKey();
  const anchor = useRef<HTMLSpanElement>(null);

  const close = () => {
    // Forgets the value, and anything the form held.
    setCreated(undefined);
    issue.reset();
    setOpen(false);
  };
  // The value is shown once: neither Escape nor a stray click may lose it.
  const guarded = created !== undefined || issue.isPending;
  const keep = (event: Event) => guarded && event.preventDefault();

  if (!offered && !open) {
    return <span ref={anchor} hidden />;
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => (next ? setOpen(true) : !guarded && close())}
    >
      <DialogTrigger asChild>
        <ActionButton
          action={action}
          variant="outline"
          size="xs"
          // The name starts with the text on the button (WCAG 2.5.3).
          aria-label={`Replace key ${item.prefix} of ${consumerName}`}
          disabled={held !== undefined}
          reason={held}
        >
          Replace
        </ActionButton>
      </DialogTrigger>
      <DialogContent
        className="grid-cols-[minmax(0,1fr)]"
        onCloseAutoFocus={(event) => {
          // The button is gone: the row takes the focus, and says what it is now.
          const row = anchor.current?.closest("li");
          if (row) {
            event.preventDefault();
            row.focus();
          }
        }}
        onEscapeKeyDown={keep}
        onPointerDownOutside={keep}
        onInteractOutside={keep}
      >
        {created ? (
          <ShownKey
            created={created}
            replaced={item.prefix}
            api={place.api}
            apiNames={place.apiNames}
            onDone={close}
          />
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>Replace key {item.prefix}…</DialogTitle>
              <DialogDescription>
                {item.status === "expired"
                  ? "Creates a new Key for the same application. It is shown once. The old one stays expired."
                  : "Creates a new Key for the same application, shown once. The old one goes on working, so you can move the application without an interruption."}
              </DialogDescription>
            </DialogHeader>
            <ReplaceForm
              item={item}
              owner={action === "owner"}
              pending={issue.isPending}
              failure={
                issue.error ? refusalOfKey(issue.error, "note") : undefined
              }
              onSubmit={(wanted) => {
                if (issue.isPending) {
                  return;
                }
                issue.mutate(
                  { kind: "replace", consumerName, keyId: item.id, ...wanted },
                  {
                    onSuccess: (answer) => {
                      setCreated(answer);
                      // The cache keeps nothing of the answer.
                      issue.reset();
                    },
                  },
                );
              }}
            />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
