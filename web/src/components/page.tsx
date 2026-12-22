// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cn } from "cn";

/** A page: a header band with the title, then the content. */
export function Page({
  title,
  description,
  badges,
  actions,
  above,
  below,
  children,
}: {
  title: string;
  /** Over the title, such as the way back. */
  above?: ReactNode;
  /** Under the title, inside the header band, such as tabs. */
  below?: ReactNode;
  description?: string | undefined;
  /** Marks that belong to the title, such as the state, next to it. */
  badges?: ReactNode;
  /** The main actions of the page, next to its title. */
  actions?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <>
      <title>{`${title} · Varco`}</title>
      <header className="border-b bg-card">
        <div
          className={cn(
            "mx-auto max-w-[1040px] px-4 pt-6 md:px-8",
            below ? "pb-0" : "pb-6",
          )}
        >
          {above}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 flex-wrap items-center gap-x-3.5 gap-y-2">
              <h1
                tabIndex={-1}
                className="min-w-0 outline-none text-2xl font-semibold tracking-tight text-balance break-words"
              >
                {title}
              </h1>
              {badges}
            </div>
            {actions}
          </div>
          {description && (
            <p className="mt-1 text-pretty text-muted-foreground">
              {description}
            </p>
          )}
          {below}
        </div>
      </header>
      <div className="mx-auto flex w-full max-w-[1040px] flex-col gap-6 px-4 py-6 md:px-8">
        {children}
      </div>
    </>
  );
}

/** A framed message for a place with nothing to show. */
export function EmptyState({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <div className="rounded-lg border bg-card px-5 py-10 text-center">
      <h2 className="font-medium">{title}</h2>
      <div className="mt-1 text-[13px] text-muted-foreground">{children}</div>
    </div>
  );
}
