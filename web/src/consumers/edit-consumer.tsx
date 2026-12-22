// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { z } from "zod";

import type { Schemas } from "@/api/client";
import { refusalOfUpdate } from "@/consumers/refusal";
import { useUpdateConsumer } from "@/consumers/use-consumers";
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
import { ActionButton } from "@/session/action-button";
import { useCan } from "@/session/permissions";

const schema = z.object({
  // Empty takes the owner away. The server checks the identity itself.
  owner: z
    .string()
    .trim()
    .max(1024, { error: "Use at most 1024 characters." })
    .refine((value) => !/\s/.test(value), {
      error: "An identity has no spaces, such as oidc:dana@example.com.",
    }),
  // Empty means the default limit.
  maxKeys: z
    .string()
    .trim()
    .refine((value) => value === "" || /^[1-9]\d{0,8}$/.test(value), {
      error: "The Key limit is a whole number, at least 1.",
    }),
});

/** What was typed, as the body of the change: only what is different. */
function changeOf(
  consumer: Schemas["Consumer"],
  { owner, maxKeys }: z.infer<typeof schema>,
): Schemas["ConsumerUpdate"] {
  const change: Schemas["ConsumerUpdate"] = {};
  if (owner !== (consumer.owner ?? "")) {
    change.owner = owner === "" ? null : owner;
  }
  const limit = maxKeys === "" ? null : Number(maxKeys);
  if (limit !== (consumer.maxKeys ?? null)) {
    change.maxKeys = limit;
  }
  return change;
}

// Mounted only while the dialog is open: it starts from the Consumer every time.
function EditConsumerForm({
  consumer,
  onDone,
}: {
  consumer: Schemas["Consumer"];
  onDone: () => void;
}) {
  const id = useId();
  const allowed = useCan("consumers.update");
  const {
    register,
    handleSubmit,
    setError,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(schema),
    defaultValues: {
      owner: consumer.owner ?? "",
      maxKeys: consumer.maxKeys === undefined ? "" : String(consumer.maxKeys),
    },
  });
  const update = useUpdateConsumer(consumer.name);

  const submit = handleSubmit((values) => {
    if (update.isPending) {
      return;
    }
    const change = changeOf(consumer, values);
    if (Object.keys(change).length === 0) {
      onDone();
      return;
    }
    // These callbacks are skipped once the form is closed.
    update.mutate(change, {
      onSuccess: onDone,
      onError: (error) => {
        const { field, message } = refusalOfUpdate(error);
        setError(field ?? "root", { message }, { shouldFocus: !!field });
      },
    });
  });

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => void submit(event)}
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={`${id}-owner`} className="text-[13px] font-medium">
          Owner
        </label>
        <Input
          id={`${id}-owner`}
          {...register("owner")}
          placeholder="oidc:dana@example.com"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={!allowed}
          aria-invalid={errors.owner ? true : undefined}
          aria-describedby={`${id}-owner-help${errors.owner ? ` ${id}-owner-error` : ""}`}
        />
        {errors.owner && (
          <p
            id={`${id}-owner-error`}
            role="alert"
            className="text-[13px] text-destructive"
          >
            {errors.owner.message}
          </p>
        )}
        <p
          id={`${id}-owner-help`}
          className="text-[13px] text-muted-foreground"
        >
          The identity of a Developer, with the prefix of the login. Leave it
          empty for no owner.
        </p>
      </div>
      <div className="flex flex-col gap-1.5">
        <label htmlFor={`${id}-limit`} className="text-[13px] font-medium">
          Key limit
        </label>
        <Input
          id={`${id}-limit`}
          {...register("maxKeys")}
          inputMode="numeric"
          autoComplete="off"
          placeholder="Default"
          disabled={!allowed}
          aria-invalid={errors.maxKeys ? true : undefined}
          aria-describedby={`${id}-limit-help${errors.maxKeys ? ` ${id}-limit-error` : ""}`}
        />
        {errors.maxKeys && (
          <p
            id={`${id}-limit-error`}
            role="alert"
            className="text-[13px] text-destructive"
          >
            {errors.maxKeys.message}
          </p>
        )}
        <p
          id={`${id}-limit-help`}
          className="text-[13px] text-muted-foreground"
        >
          The most Keys that are not revoked, at least 1. Leave it empty for the
          default limit. It applies only to a Consumer that has an owner.
        </p>
      </div>
      {errors.root && (
        <p role="alert" className="text-[13px] break-words text-destructive">
          {errors.root.message}
        </p>
      )}
      <DialogFooter>
        <DialogClose asChild>
          <Button type="button" variant="outline">
            Cancel
          </Button>
        </DialogClose>
        <ActionButton
          action="consumers.update"
          type="submit"
          disabled={update.isPending}
        >
          {update.isPending ? "Saving…" : "Save"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/** The button that changes the owner and the Key limit of a Consumer. */
export function EditConsumer({
  consumer,
  variant = "outline",
  size = "sm",
}: {
  consumer: Schemas["Consumer"];
  variant?: "default" | "outline";
  size?: "sm" | "xs";
}) {
  const [open, setOpen] = useState(false);
  const { name } = consumer;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton
          action="consumers.update"
          variant={variant}
          size={size}
          // The name starts with the text on the button (WCAG 2.5.3).
          aria-label={`Edit owner and Key limit of ${name}`}
          disabled={consumer.deleting}
          reason="This Consumer is being deleted."
        >
          Edit
        </ActionButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Edit {name}</DialogTitle>
          <DialogDescription>
            Change who owns this Consumer and how many Keys it may hold. Only
            what you change is sent.
          </DialogDescription>
        </DialogHeader>
        <EditConsumerForm consumer={consumer} onDone={() => setOpen(false)} />
      </DialogContent>
    </Dialog>
  );
}
