// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";

/** A page: its name, what it is about in a sentence, then the content. */
export function Page({
  title,
  mark,
  description,
  actions,
  above,
  embedded = false,
  children,
}: {
  title: string;
  /** A short tag under the title. */
  mark?: ReactNode;
  /** Over the title, such as the way back. */
  above?: ReactNode;
  description?: ReactNode;
  /** Next to a list that is the page and has its title. */
  embedded?: boolean;
  /** The main actions of the page, next to its title. */
  actions?: ReactNode;
  children?: ReactNode;
}) {
  const Title = embedded ? "h2" : "h1";
  return (
    <div className="flex w-full max-w-[1120px] flex-col gap-8 px-4 pt-7 pb-14 md:px-8 xl:px-11">
      {!embedded && <title>{`${title} · Varco`}</title>}
      <header>
        {above}
        <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
          <div className="flex min-w-0 flex-[1_1_380px] flex-col gap-2.5">
            <Title
              {...(!embedded && { tabIndex: -1 })}
              className="text-[clamp(2rem,3.4vw,2.875rem)] leading-[1.05] font-semibold tracking-[-0.035em] wrap-anywhere text-balance outline-none"
            >
              {title}
            </Title>
            {mark && <div className="flex">{mark}</div>}
            {description && (
              <p className="max-w-[60ch] text-lg leading-normal text-pretty text-text-2">
                {description}
              </p>
            )}
          </div>
          {actions}
        </div>
      </header>
      {children}
    </div>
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
