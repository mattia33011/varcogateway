// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type ReactNode } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { z } from "zod";

import type { Schemas } from "@/api/client";
import { nameSchema } from "@/api/name";
import { noteSchema } from "@/apis/key-note";
import { refusalOfKey } from "@/apis/key-refusal";
import { ShownKey } from "@/apis/shown-key";
import { useIssueKey } from "@/apis/use-access";
import { Example } from "@/components/example";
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
import {
  dayChoices,
  endOf,
  firstLifetime,
  maxEnd,
  useMaxLifetime,
} from "@/consumers/expiry";
import { ExpiryField } from "@/consumers/expiry-field";
import { ActionButton } from "@/session/action-button";
import { EnvironmentField } from "@/environments/environment-field";
import { useEnvironments } from "@/environments/use-environments";
import { useCan, type Gate } from "@/session/permissions";

type Created = Schemas["KeyCreated"];

/** What is asked before a Key exists: the name of a new Consumer, or a note. */
function KeyForm({
  consumerName,
  pending,
  failure,
  onSubmit,
  action,
  place,
}: {
  action: Gate;
  consumerName: string | undefined;
  pending: boolean;
  failure: { field: boolean; message: string } | undefined;
  onSubmit: (
    value: string,
    expiresAt: string | undefined,
    environment: string | undefined,
  ) => void;
  /** Of the API the Key is asked from. */
  place: string | undefined;
}) {
  const id = useId();
  const maxDays = useMaxLifetime();
  const [lifetime, setLifetime] = useState(() => firstLifetime(maxDays));
  const [problem, setProblem] = useState<string>();
  const environments = useEnvironments();
  const [environment, setEnvironment] = useState(place ?? "");
  const [unplaced, setUnplaced] = useState(false);
  // The first Key of a new Consumer is for the API it is made on.
  const choosing = consumerName !== undefined && environments.length > 0;
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(
      z.object({ value: consumerName ? noteSchema : nameSchema }),
    ),
    defaultValues: { value: "" },
  });
  const fieldError =
    errors.value?.message ?? (failure?.field ? failure.message : undefined);
  const allowed = useCan(action);

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) =>
        void handleSubmit(({ value }) => {
          const end = endOf(lifetime, maxEnd(maxDays));
          setProblem(end.problem);
          const nowhere = choosing && !environment;
          setUnplaced(nowhere);
          if (!end.problem && !nowhere) {
            onSubmit(value, end.expiresAt, environment || undefined);
          }
        })(event)
      }
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={id} className="text-[13px] font-medium">
          {consumerName ? "Note (optional)" : "Name of the Consumer"}
        </label>
        <Input
          id={id}
          {...register("value")}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={!allowed || pending}
          aria-invalid={fieldError ? true : undefined}
          aria-describedby={`${id}-help${fieldError ? ` ${id}-error` : ""}`}
        />
        {fieldError && (
          <p
            id={`${id}-error`}
            role="alert"
            className="text-[13px] text-destructive"
          >
            {fieldError}
          </p>
        )}
        <p id={`${id}-help`} className="text-[13px] text-muted-foreground">
          {consumerName
            ? "A reminder of who holds this key. It is not secret."
            : "A new Consumer is created with its first key and an Access to this API. Lowercase letters, digits and hyphens. It cannot be changed later."}
          <Example>{consumerName ? "Laptop of Ada" : "mobile-app"}</Example>
        </p>
      </div>
      {choosing && (
        <EnvironmentField
          environments={environments}
          value={environment}
          onChange={(next) => {
            setUnplaced(false);
            setEnvironment(next);
          }}
          empty="Choose an environment"
          problem={unplaced ? "Choose an environment." : undefined}
          disabled={!allowed || pending}
        />
      )}
      <ExpiryField
        value={lifetime}
        onChange={(next) => {
          setProblem(undefined);
          setLifetime(next);
        }}
        days={dayChoices(maxDays)}
        none={maxDays ? undefined : "No expiry"}
        latest={maxEnd(maxDays)}
        problem={problem}
        disabled={!allowed || pending}
        help={
          maxDays
            ? `A Key lasts ${maxDays} days at most here.`
            : "It can be brought forward later, never postponed."
        }
      />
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
        <ActionButton action={action} type="submit" disabled={pending}>
          {pending ? "Creating…" : "Create key"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/**
 * A button that creates a Key, with its dialogs: the form, then the value once.
 * With a `consumerName` it adds a Key to that Consumer; without, it creates a
 * Consumer with its first Key and an Access to `api`.
 */
export function IssueKey({
  api,
  apiNames,
  consumerName,
  children,
  variant,
  size = "sm",
  disabled,
  reason,
  label,
  owner,
}: {
  api?: Schemas["Api"] | undefined;
  /** With a `consumerName`: the APIs it has an Access to, for the example. */
  apiNames?: string[];
  consumerName?: string;
  children: ReactNode;
  variant?: "default" | "outline";
  size?: "sm" | "default";
  disabled?: boolean;
  /** Why it is unavailable, readable and focusable, with `disabled`. */
  reason?: string;
  /** The person owns the Consumer: no action of the contract is needed. */
  owner?: boolean;
  /** Names the button when its text is not enough, such as in a table row. */
  label?: string;
}) {
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<Created | undefined>();
  const issue = useIssueKey();
  const field = consumerName ? "note" : "name";
  const action: Gate = owner
    ? "owner"
    : consumerName
      ? "keys.create"
      : "apis.addKey";
  const failure = issue.error ? refusalOfKey(issue.error, field) : undefined;

  const close = () => {
    // Forgets the value, and anything the form held.
    setCreated(undefined);
    issue.reset();
    setOpen(false);
  };

  function submit(
    value: string,
    expiresAt: string | undefined,
    environment: string | undefined,
  ) {
    if (issue.isPending) {
      return;
    }
    issue.mutate(
      consumerName
        ? { kind: "new", consumerName, note: value, expiresAt, environment }
        : { kind: "add", apiName: api!.name, name: value, expiresAt },
      {
        onSuccess: (answer) => {
          setCreated(answer);
          // The cache keeps nothing of the answer.
          issue.reset();
        },
      },
    );
  }

  // Neither a stray click nor Escape may lose a value that is shown once, or
  // an answer that is on its way.
  const guarded = created !== undefined || issue.isPending;
  const keep = (event: Event) => guarded && event.preventDefault();

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => (next ? setOpen(true) : !guarded && close())}
    >
      <DialogTrigger asChild>
        <ActionButton
          action={action}
          {...(reason && { reason })}
          variant={variant ?? "default"}
          size={size}
          disabled={disabled ?? false}
          aria-label={label}
        >
          {children}
        </ActionButton>
      </DialogTrigger>
      <DialogContent
        // A long value wraps instead of widening the dialog.
        className="grid-cols-[minmax(0,1fr)]"
        onEscapeKeyDown={keep}
        onPointerDownOutside={keep}
        onInteractOutside={keep}
      >
        {created ? (
          <ShownKey
            created={created}
            api={api}
            apiNames={apiNames}
            onDone={close}
          />
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>
                {consumerName ? `New key for ${consumerName}` : "Add key"}
              </DialogTitle>
              <DialogDescription>
                {consumerName
                  ? "The key is shown once, after you create it."
                  : `Creates a Consumer with a key that can call this API${api?.environment ? `, and others of ${api.environment} it gets an Access to` : ""}. The key is shown once, after you create it.`}
              </DialogDescription>
            </DialogHeader>
            <KeyForm
              action={action}
              consumerName={consumerName}
              pending={issue.isPending}
              failure={failure}
              place={api?.environment}
              onSubmit={submit}
            />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
