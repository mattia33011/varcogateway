// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { cn } from "cn";
import { Link } from "react-router";

import { explain } from "@/api/explain";
import { Gate, type GateKind } from "@/components/gate";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";

const wordColors: Record<GateKind, string> = {
  ready: "text-primary",
  public: "text-primary",
  waiting: "text-warning",
  error: "text-destructive",
  draft: "text-text-3",
};

/** One thing of the list: its gate, its name, a line about it, a word. */
export function ListRow({
  to,
  current,
  gate,
  name,
  word,
  children,
}: {
  to: string;
  /** It is the one open next to the list. */
  current: boolean;
  gate: GateKind;
  name: string;
  word: string;
  children: ReactNode;
}) {
  return (
    <li>
      <Link
        to={to}
        aria-current={current ? "page" : undefined}
        className={cn(
          "flex min-h-16 items-center gap-3.5 rounded-xl px-3 py-2.5 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset",
          current && "bg-row-current hover:bg-row-current",
        )}
      >
        <Gate kind={gate} />
        <span className="flex min-w-0 flex-1 flex-col gap-px">
          <strong className="text-base leading-snug font-semibold wrap-anywhere">
            {name}
          </strong>{" "}
          <span className="text-[13px] wrap-anywhere text-text-3">
            {children}
          </span>
        </span>{" "}
        <span
          className={cn(
            "max-w-28 shrink-0 text-right text-[13px] font-medium",
            wordColors[gate],
          )}
        >
          {word}
        </span>
      </Link>
    </li>
  );
}

export function ListGroup({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <section className="flex flex-col gap-0.5">
      <h2 className="mx-3 my-1.5 font-sans text-sm font-semibold tracking-normal text-text-3">
        {title}
      </h2>
      <ul aria-label={title} className="flex flex-col gap-0.5">
        {children}
      </ul>
    </section>
  );
}

/** Words over the list, when it has something to say about itself. */
export function ListMessage({
  role,
  children,
}: {
  role: "status" | "alert";
  children: ReactNode;
}) {
  return (
    <div
      role={role}
      className="flex flex-col items-start gap-3 px-3 text-[13px] wrap-anywhere text-text-2"
    >
      {children}
    </div>
  );
}

export function ListSearch({
  label,
  value,
  onChange,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <Input
      type="search"
      className="shrink-0"
      aria-label={label}
      placeholder={label}
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  );
}

/** Nothing has the search: says so, and takes it away. */
export const NoMatch = ({
  what,
  search,
  onClear,
}: {
  /** "API", "Consumer", "request". */
  what: string;
  search: string;
  onClear: () => void;
}) => (
  <ListMessage role="status">
    <p>
      No {what} matches “{search.trim()}”.
    </p>
    <Button variant="outline" onClick={onClear}>
      Clear the search
    </Button>
  </ListMessage>
);

/** The first answer, while it is on its way or when it did not come. */
export function ListPending({
  what,
  error,
  onRetry,
}: {
  /** "APIs", "Consumers", "requests". */
  what: string;
  error: Error | null;
  onRetry: () => void;
}) {
  return error ? (
    <ListMessage role="alert">
      <p>
        <strong className="font-semibold">The {what} could not be read.</strong>{" "}
        {explain(error)}
      </p>
      <Button variant="outline" onClick={onRetry}>
        Try again
      </Button>
    </ListMessage>
  ) : (
    <div role="status" className="flex flex-col gap-2 px-3">
      <span className="sr-only">Loading {what}…</span>
      {[0, 1, 2, 3].map((row) => (
        <Skeleton key={row} className="h-14 rounded-xl" />
      ))}
    </div>
  );
}

/** The list was read, but not again since. */
export function ListOutdated({
  error,
  onRetry,
}: {
  /** Why it could not be read again, when that is known. */
  error: Error | null;
  onRetry: () => void;
}) {
  return (
    <ListMessage role="status">
      <p>
        {error
          ? `The list could not be read again: ${explain(error)} States may be out of date.`
          : "States may be out of date."}
      </p>
      <Button variant="outline" onClick={onRetry}>
        Try again
      </Button>
    </ListMessage>
  );
}

/**
 * A list always at hand and, next to it, the one thing that is open. Where
 * there is room for one of the two, the address says which.
 */
export function ListAndDetail({
  title,
  label,
  onList,
  action,
  list,
  children,
}: {
  title: string;
  label: string;
  /** The list is the page: then its title is the one of the page. */
  onList: boolean;
  /** Next to the title, such as New. */
  action?: ReactNode;
  list: ReactNode;
  children: ReactNode;
}) {
  const Title = onList ? "h1" : "p";
  return (
    <div className="lg:flex">
      {onList && <title>{`${title} · Varco`}</title>}
      <section
        aria-label={label}
        className={cn(
          "flex shrink-0 flex-col gap-4 bg-sidebar px-3.5 py-6 lg:sticky lg:top-0 lg:h-svh lg:w-[330px] lg:overflow-y-auto",
          !onList && "max-lg:hidden",
        )}
      >
        <div className="flex items-center justify-between gap-3 px-3">
          <Title
            {...(onList && { tabIndex: -1 })}
            className="font-display text-[26px] leading-tight font-semibold tracking-[-0.03em] outline-none"
          >
            {title}
          </Title>
          {action}
        </div>
        {list}
      </section>
      <div className={cn("min-w-0 flex-1", onList && "max-lg:hidden")}>
        {children}
      </div>
    </div>
  );
}

/** What stands next to a list while nothing is open. */
export function ListHome({
  title,
  children,
}: {
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className="flex w-full max-w-[1120px] flex-col gap-9 px-4 pt-7 pb-14 md:px-8 xl:px-11">
      <h2 className="max-w-[18ch] text-[clamp(2rem,3.4vw,2.875rem)] leading-[1.05] font-semibold tracking-[-0.035em] text-balance">
        {title}
      </h2>
      {children}
    </div>
  );
}

/** The things of a list that need a person, each with why. */
export const Needs = ({
  outdated,
  children,
}: {
  outdated: boolean;
  children: ReactNode;
}) => (
  <section aria-labelledby="needs-you">
    <h3
      id="needs-you"
      className="pb-3 text-xl font-semibold tracking-[-0.015em]"
    >
      {outdated ? "Needed you at the last read" : "What needs you"}
    </h3>
    <ul>{children}</ul>
  </section>
);

export function Need({
  to,
  gate,
  name,
  word,
  children,
}: {
  to: string;
  gate: GateKind;
  name: string;
  word: string;
  children: ReactNode;
}) {
  return (
    <li className="flex items-start gap-4 border-t py-4">
      <Gate kind={gate} />
      <div className="flex min-w-0 flex-col gap-1">
        <p className="text-base">
          <Link
            to={to}
            className="inline-block min-h-6 font-semibold underline decoration-border underline-offset-4 hover:decoration-current"
          >
            {name}
          </Link>
          <span className="text-text-3">, {word}</span>
        </p>
        <div className="max-w-[70ch] text-pretty wrap-anywhere text-text-2">
          {children}
        </div>
      </div>
    </li>
  );
}
