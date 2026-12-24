// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useRef, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { PlusIcon } from "lucide-react";
import { useForm } from "react-hook-form";
import { useNavigate } from "react-router";
import { z } from "zod";

import { api, body, type Schemas } from "@/api/client";
import { nameSchema } from "@/api/name";
import { apisQuery } from "@/api/queries";
import { refusalOfName } from "@/apis/create-refusal";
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
import { ActionButton } from "@/session/action-button";
import { useCan } from "@/session/permissions";

const schema = z.object({ name: nameSchema });

const createDraft = async (name: string) =>
  body(await api.POST("/apis", { body: { name } }));

/**
 * Asks for the name of a new API. Mounted only while its dialog is open: it
 * starts empty every time.
 */
export function NameApiForm({
  create: write,
  example,
  onCreated,
}: {
  create: (name: string) => Promise<Schemas["Api"]>;
  example: string;
  onCreated: (api: Schemas["Api"]) => void;
}) {
  const id = useId();
  const client = useQueryClient();
  const allowed = useCan("apis.create");
  const {
    register,
    handleSubmit,
    setError,
    formState: { errors },
  } = useForm({
    resolver: zodResolver(schema),
    defaultValues: { name: "" },
  });
  const create = useMutation({
    mutationFn: write,
    // Also after a failure: without an answer, the draft may exist.
    onSettled: () =>
      void client.invalidateQueries({ queryKey: apisQuery.queryKey }),
  });

  const submit = handleSubmit(({ name }) => {
    if (create.isPending) {
      return;
    }
    // These callbacks are skipped once the form is closed: a late answer takes
    // nobody anywhere.
    create.mutate(name, {
      onSuccess: onCreated,
      onError: (error) => {
        const { field, message } = refusalOfName(error);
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
          <Example>{example}</Example>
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
          action="apis.create"
          type="submit"
          disabled={create.isPending}
        >
          {create.isPending ? "Creating…" : "Create draft"}
        </ActionButton>
      </DialogFooter>
    </form>
  );
}

/** The button that creates an API, with its dialog. */
export function CreateApi() {
  const [open, setOpen] = useState(false);
  const created = useRef(false);
  const navigate = useNavigate();
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ActionButton action="apis.create" aria-label="New API">
          <PlusIcon aria-hidden />
          New
        </ActionButton>
      </DialogTrigger>
      <DialogContent
        onCloseAutoFocus={(event) => {
          // The page of the new API takes the focus, not this button.
          if (created.current) {
            created.current = false;
            event.preventDefault();
          }
        }}
      >
        <DialogHeader>
          <DialogTitle>New API</DialogTitle>
          <DialogDescription>
            A draft only needs a name. It exposes nothing until you deploy it.
          </DialogDescription>
        </DialogHeader>
        <NameApiForm
          create={createDraft}
          example="bookings"
          onCreated={({ name }) => {
            created.current = true;
            setOpen(false);
            void navigate(`/apis/${name}`);
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
