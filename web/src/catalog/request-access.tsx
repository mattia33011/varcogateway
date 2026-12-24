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
import { Box, Notice } from "@/components/box";
import { Example } from "@/components/example";
import { Button } from "@/components/ui/button";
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
    reset,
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
    // These callbacks are skipped once the page is left: a late answer
    // changes nothing on the screen.
    request.mutate(
      { apiName, application, ...(reason.trim() && { reason: reason.trim() }) },
      {
        onSuccess: () => {
          // Empty for the next one; the focus stays on the button.
          reset();
          onSent(application);
        },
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
      aria-label={`Ask for access to ${apiName}`}
      className="flex flex-col gap-4"
      onSubmit={(event) => void submit(event)}
    >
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
          <Example>checkout-web</Example>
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
          What the application does with this API. Whoever decides reads it.{" "}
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
      <Button
        type="submit"
        className="self-start"
        aria-disabled={request.isPending}
      >
        {request.isPending ? "Sending…" : "Send request"}
      </Button>
    </form>
  );
}

/** Asks for access to an API, on its page. */
export function RequestAccess({ api }: { api: Schemas["CatalogApi"] }) {
  const [sent, setSent] = useState<string>();
  return (
    <Box title={requestLabel(api)}>
      <div className="flex max-w-[600px] flex-col gap-5">
        {sent && (
          <Notice tone="info" role="status" title="Request sent">
            <p>
              An Operator will decide on{" "}
              <span className="font-mono">{sent}</span>. You find the answer
              here and in My apps.
            </p>
          </Notice>
        )}
        {api.requestable ? (
          <RequestForm apiName={api.name} onSent={setSent} />
        ) : (
          <p>{api.notRequestable?.message ?? "It takes no requests now."}</p>
        )}
      </div>
    </Box>
  );
}
