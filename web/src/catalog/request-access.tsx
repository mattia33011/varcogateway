// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm, useWatch } from "react-hook-form";
import { z } from "zod";

import type { Schemas } from "@/api/client";
import { nameSchema } from "@/api/name";
import { refusalOfRequest } from "@/catalog/refusal";
import { requestLabel } from "@/catalog/list";
import { useRequestAccess } from "@/catalog/use-catalog";
import { ReasonButton } from "@/components/reason-button";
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
import { Textarea } from "@/components/ui/textarea";

export const reasonMaxLength = 500;

const schema = z.object({
  application: nameSchema,
  reason: z
    .string()
    .max(reasonMaxLength, `Use at most ${reasonMaxLength} characters.`),
});

type Values = z.input<typeof schema>;

function FieldError({ id, message }: { id: string; message?: string }) {
  return message ? (
    <p id={id} role="alert" className="text-[13px] text-destructive">
      {message}
    </p>
  ) : null;
}

// Mounted only while the dialog is open: it starts empty every time.
function RequestForm({
  apiName,
  onSent,
}: {
  apiName: string;
  onSent: (application: string) => void;
}) {
  const id = useId();
  const {
    register,
    handleSubmit,
    setError,
    control,
    formState: { errors },
  } = useForm<Values, unknown, z.output<typeof schema>>({
    resolver: zodResolver(schema),
    // The name is checked as it is typed.
    mode: "onChange",
    defaultValues: { application: "", reason: "" },
  });
  const request = useRequestAccess();
  const reasonLength = useWatch({ control, name: "reason" }).length;

  const submit = handleSubmit(({ application, reason }) => {
    if (request.isPending) {
      return;
    }
    // These callbacks are skipped once the form is closed: a late answer
    // changes nothing on the screen.
    request.mutate(
      { apiName, application, ...(reason.trim() && { reason: reason.trim() }) },
      {
        onSuccess: () => onSent(application),
        onError: (error) => {
          const { field, message } = refusalOfRequest(error);
          setError(field ?? "root", { message }, { shouldFocus: !!field });
        },
      },
    );
  });

  const applicationError = errors.application?.message;
  const reasonError = errors.reason?.message;

  return (
    <form
      noValidate
      className="flex flex-col gap-4"
      onSubmit={(event) => void submit(event)}
    >
      <div className="flex flex-col gap-1.5">
        <span className="text-[13px] font-medium">API</span>
        <span className="font-mono text-sm break-all">{apiName}</span>
      </div>
      <div className="flex flex-col gap-1.5">
        <label
          htmlFor={`${id}-application`}
          className="text-[13px] font-medium"
        >
          Application name
        </label>
        <Input
          id={`${id}-application`}
          {...register("application")}
          placeholder="checkout-web"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          aria-invalid={applicationError ? true : undefined}
          aria-describedby={`${id}-application-help${applicationError ? ` ${id}-application-error` : ""}`}
        />
        <FieldError
          id={`${id}-application-error`}
          {...(applicationError && { message: applicationError })}
        />
        <p
          id={`${id}-application-help`}
          className="text-[13px] text-muted-foreground"
        >
          Lowercase letters, digits and hyphens, at most 63 characters. It
          becomes the name of your application, and cannot be changed later.
        </p>
      </div>
      <div className="flex flex-col gap-1.5">
        <label htmlFor={`${id}-reason`} className="text-[13px] font-medium">
          Reason{" "}
          <span className="font-normal text-muted-foreground">(optional)</span>
        </label>
        <Textarea
          id={`${id}-reason`}
          {...register("reason")}
          aria-invalid={reasonError ? true : undefined}
          aria-describedby={`${id}-reason-help${reasonError ? ` ${id}-reason-error` : ""}`}
        />
        <FieldError
          id={`${id}-reason-error`}
          {...(reasonError && { message: reasonError })}
        />
        <p
          id={`${id}-reason-help`}
          className="text-[13px] text-muted-foreground"
        >
          What the application does with this API. The approver reads it.{" "}
          <span className="tabular-nums">
            {reasonLength} / {reasonMaxLength}
          </span>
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
        <Button type="submit" disabled={request.isPending}>
          {request.isPending ? "Sending…" : "Send request"}
        </Button>
      </DialogFooter>
    </form>
  );
}

/**
 * The button that asks for access to an API, with its dialog. An API that takes
 * no request keeps the button, unavailable and with its reason.
 */
export function RequestAccess({
  api,
  onSent,
}: {
  api: Schemas["CatalogApi"];
  /** Called when the request is made, with the name of the application. */
  onSent: (apiName: string, application: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const label = requestLabel(api);
  const reason = api.requestable ? undefined : api.notRequestable?.message;
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <ReasonButton
          size="sm"
          variant={api.applications.length > 0 ? "outline" : "default"}
          reason={reason ?? (api.requestable ? undefined : "Not available.")}
          aria-label={`${label} on ${api.name}`}
        >
          {label}
        </ReasonButton>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Request access to {api.name}</DialogTitle>
          <DialogDescription>
            An Operator who manages this API decides. Once it is approved, you
            create the Key yourself.
          </DialogDescription>
        </DialogHeader>
        <RequestForm
          apiName={api.name}
          onSent={(application) => {
            setOpen(false);
            onSent(api.name, application);
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
