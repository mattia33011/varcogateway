// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useNavigate } from "react-router";
import { z } from "zod";

import { nameSchema } from "@/api/name";
import { refusalOfConsumer } from "@/consumers/refusal";
import { useCreateConsumer } from "@/consumers/use-consumers";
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

const schema = z.object({ name: nameSchema });

// Mounted only while the dialog is open: it starts empty every time.
function CreateConsumerForm() {
  const id = useId();
  const navigate = useNavigate();
  const allowed = useCan("consumers.create");
  const {
    register,
    handleSubmit,
    setError,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(schema),
    defaultValues: { name: "" },
  });
  const create = useCreateConsumer();

  const submit = handleSubmit(({ name }) => {
    if (create.isPending) {
      return;
    }
    // These callbacks are skipped once the form is closed: a late answer takes
    // nobody anywhere.
    create.mutate(name, {
      onSuccess: (created) => void navigate(`/consumers/${created.name}`),
      onError: (error) => {
        const { field, message } = refusalOfConsumer(error);
        setError(field ? "name" : "root", { message }, { shouldFocus: field });
      },
    });
  });

  const fieldError = errors.name?.message;

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => void submit(event)}
    >
      <div className="flex flex-col gap-1.5">
        <label htmlFor={id} className="text-[13px] font-medium">
          Name
        </label>
        <Input
          id={id}
          {...register("name")}
          placeholder="mobile-app"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={!allowed}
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
          Lowercase letters, digits and hyphens. It cannot be changed later.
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
          action="consumers.create"
          type="submit"
          disabled={create.isPending}
        >
          {create.isPending ? "Creating…" : "Create Consumer"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/** The button that creates a Consumer, with its dialog. */
export function CreateConsumer({
  label = "New Consumer",
  variant,
}: {
  /** The text of the button; the dialog is always titled New Consumer. */
  label?: string;
  variant?: "default" | "outline";
}) {
  const [open, setOpen] = useState(false);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton action="consumers.create" variant={variant ?? "default"}>
          {label}
        </ActionButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New Consumer</DialogTitle>
          <DialogDescription>
            A Consumer starts with a name only. Create a key for it, and give it
            Access to the APIs it may call.
          </DialogDescription>
        </DialogHeader>
        <CreateConsumerForm />
      </DialogContent>
    </Dialog>
  );
}
