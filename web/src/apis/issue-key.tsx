// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState, type ReactNode } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useQueries } from "@tanstack/react-query";
import { useForm } from "react-hook-form";
import { z } from "zod";

import type { Schemas } from "@/api/client";
import { nameSchema } from "@/api/name";
import { apiQuery } from "@/api/queries";
import { callAddress, callExample } from "@/apis/call-example";
import { refusalOfKey } from "@/apis/key-refusal";
import { useIssueKey } from "@/apis/use-access";
import { OneTimeKey } from "@/components/one-time-key";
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
import { ActionButton } from "@/session/action-button";
import { useCan, type Gate } from "@/session/permissions";

const noteSchema = z
  .string()
  .max(200, { error: "Use at most 200 characters." });

type Created = Schemas["KeyCreated"];
type Copied = "key" | "example" | "failed" | undefined;

/**
 * The API an example call is for. From an API page it is that API. From a
 * Consumer page it is one of the APIs the Consumer has an Access to, read for
 * the occasion: the first deployed one, or the one the person picks.
 */
function useCallTarget(
  api: Schemas["Api"] | undefined,
  apiNames: string[] | undefined,
) {
  const reads = useQueries({
    queries: (api ? [] : (apiNames ?? [])).map(apiQuery),
  });
  const [picked, pick] = useState<string>();
  const known = reads.flatMap(({ data }) => (data ? [data] : []));
  const target =
    api ??
    known.find(({ name }) => name === picked) ??
    known.find(({ deployed }) => deployed) ??
    known[0];
  return { target, known, pick };
}

/**
 * The value of a Key, once. It lives in the state of this component and
 * nowhere else: not in the address, the storage, the cache, a log or an error.
 * The dialog that holds it unmounts it when it closes.
 */
function ShownKey({
  created,
  api,
  apiNames,
  onDone,
}: {
  created: Created;
  api: Schemas["Api"] | undefined;
  apiNames: string[] | undefined;
  onDone: () => void;
}) {
  const [copied, setCopied] = useState<Copied>();
  const { target, known, pick } = useCallTarget(api, apiNames);
  const pickerId = useId();
  const { address, deployed } = callAddress(target);
  const example = callExample(address, created.value);

  async function copy(text: string, what: "key" | "example") {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(what);
    } catch {
      setCopied("failed");
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Key of {created.consumerName}</DialogTitle>
        <DialogDescription>
          Key {created.key.prefix}… was created.
        </DialogDescription>
      </DialogHeader>
      <OneTimeKey
        value={created.value}
        copied={copied === "key"}
        message={
          copied === "key"
            ? "Key copied."
            : copied === "failed"
              ? "The browser did not allow copying: select the text and copy it by hand."
              : ""
        }
        onCopy={() => void copy(created.value, "key")}
      />
      <p className="text-[13px] text-muted-foreground">
        Escape and a click outside do not close this window: choose Done when
        you have copied the key.
      </p>
      <div className="flex flex-col gap-1.5">
        <span className="text-[13px] font-medium">Example call</span>
        {known.length > 1 && (
          <div className="flex items-center gap-2 text-[13px]">
            <label htmlFor={pickerId} className="text-muted-foreground">
              For the API
            </label>
            <NativeSelect
              id={pickerId}
              value={target?.name}
              onChange={(event) => pick(event.target.value)}
              className="h-9 w-auto text-[13px]"
            >
              {known.map(({ name }) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </NativeSelect>
          </div>
        )}
        <pre
          tabIndex={0}
          aria-label="Example call"
          className="overflow-auto rounded-md border bg-code px-3 py-2 font-mono text-[12.5px]"
        >
          {example}
        </pre>
        {!deployed && (
          <p className="text-[13px] text-muted-foreground">
            This API is not deployed: it answers once you deploy it.
          </p>
        )}
        {target?.deployedSpec?.protection === "public" && (
          <p className="text-[13px] text-muted-foreground">
            This API is public: it answers without a key.
          </p>
        )}
      </div>
      <p role="status" className="sr-only">
        {copied === "example" && "Example copied."}
      </p>
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          onClick={() => void copy(example, "example")}
        >
          {copied === "example" ? "Example copied" : "Copy example"}
        </Button>
        <Button type="button" onClick={onDone}>
          Done
        </Button>
      </DialogFooter>
    </>
  );
}

/** What is asked before a Key exists: the name of a new Consumer, or a note. */
function KeyForm({
  consumerName,
  pending,
  failure,
  onSubmit,
  action,
}: {
  action: Gate;
  consumerName: string | undefined;
  pending: boolean;
  failure: { field: boolean; message: string } | undefined;
  onSubmit: (value: string) => void;
}) {
  const id = useId();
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
        void handleSubmit(({ value }) => onSubmit(value))(event)
      }
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={id} className="text-[13px] font-medium">
          {consumerName ? "Note (optional)" : "Name of the Consumer"}
        </label>
        <Input
          id={id}
          {...register("value")}
          placeholder={consumerName ? "Laptop of Ada" : "mobile-app"}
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
        </p>
      </div>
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

  function submit(value: string) {
    if (issue.isPending) {
      return;
    }
    issue.mutate(
      consumerName
        ? { kind: "new", consumerName, note: value }
        : { kind: "add", apiName: api!.name, name: value },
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
                  : "Creates a Consumer with a key that can call this API. The key is shown once, after you create it."}
              </DialogDescription>
            </DialogHeader>
            <KeyForm
              action={action}
              consumerName={consumerName}
              pending={issue.isPending}
              failure={failure}
              onSubmit={submit}
            />
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
