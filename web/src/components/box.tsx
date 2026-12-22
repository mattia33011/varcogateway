// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, type ReactNode } from "react";
import { cn } from "cn";

/** A framed section with a title, rows or fields, and an optional footer. */
export function Box({
  title,
  description,
  aside,
  footer,
  children,
}: {
  title: string;
  description?: ReactNode;
  /** Next to the title. */
  aside?: ReactNode;
  footer?: ReactNode;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <section
      aria-labelledby={id}
      className="overflow-hidden rounded-lg border bg-card"
    >
      <div className="flex flex-wrap items-start justify-between gap-3 px-5 py-4">
        <div className="min-w-0">
          <h2 id={id} className="text-base font-semibold tracking-tight">
            {title}
          </h2>
          {description && (
            <p className="mt-1 text-[13px] text-pretty text-muted-foreground">
              {description}
            </p>
          )}
        </div>
        {aside}
      </div>
      {children}
      {footer && (
        <div className="flex min-h-12 flex-wrap items-center justify-end gap-3 border-t bg-background px-5 py-2.5 text-[13px] text-muted-foreground">
          {footer}
        </div>
      )}
    </section>
  );
}

const tones = {
  neutral: "bg-card",
  info: "border-primary-border bg-primary-soft",
  warning: "border-warning/50 bg-warning-soft",
  error: "border-danger-border bg-danger-soft",
};

/** A message that stands out from the content around it. */
export function Notice({
  tone,
  title,
  role,
  children,
}: {
  tone: keyof typeof tones;
  title?: string;
  role?: "status" | "alert";
  children?: ReactNode;
}) {
  return (
    <div
      role={role}
      aria-label={title}
      className={cn(
        "flex flex-col gap-2 rounded-lg border px-5 py-4 break-words",
        tones[tone],
      )}
    >
      {title && <h2 className="font-medium">{title}</h2>}
      {children}
    </div>
  );
}
