// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState, type MouseEvent } from "react";
import { cn } from "cn";
import { useSearchParams } from "react-router";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { useRestoreFocus } from "@/components/use-restore-focus";
import { DecisionDialog, type Decision } from "@/requests/decision-dialog";
import {
  countByFilter,
  defaultFilter,
  filters,
  parseFilter,
  selectRequests,
} from "@/requests/list";
import { RequestsTable } from "@/requests/requests-table";
import { useRequests, type Verb } from "@/requests/use-requests";

/** Search and filter live in the address, so that going back finds them. */
function useSelection() {
  const [params, setParams] = useSearchParams();
  const set = (values: Record<string, string>) =>
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        for (const [key, value] of Object.entries(values)) {
          if (value) {
            next.set(key, value);
          } else {
            next.delete(key);
          }
        }
        return next;
      },
      // At once, or the cursor of the search field would jump.
      { replace: true, flushSync: true },
    );
  return {
    search: params.get("q") ?? "",
    filter: parseFilter(params.get("filter")),
    setSearch: (search: string) => set({ q: search }),
    setFilter: (filter: string) =>
      set({ filter: filter === defaultFilter ? "" : filter }),
    clear: () => set({ q: "", filter: "" }),
  };
}

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading requests…</span>
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-16 rounded-lg" />
      ))}
    </div>
  );
}

function Failure({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <div role="alert">
      <EmptyState title="The requests could not be read">
        <p className="break-words">{explain(error)}</p>
        <Button
          variant="outline"
          size="sm"
          className="mt-4 text-foreground"
          onClick={onRetry}
        >
          Try again
        </Button>
      </EmptyState>
    </div>
  );
}

function Outdated({
  error,
  onRetry,
}: {
  error: Error | null;
  onRetry: () => void;
}) {
  return (
    <div
      role="status"
      className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-warning/50 bg-warning-soft px-5 py-3"
    >
      <p className="min-w-0 break-words">
        {error
          ? `The list could not be read again: ${explain(error)} It may be out of date.`
          : "The list may be out of date."}
      </p>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

function Undecidable({ count }: { count: number }) {
  return (
    <Notice tone="info" role="status">
      <p>
        {count === 1
          ? "1 request is for an API you cannot decide."
          : `${count} requests are for APIs you cannot decide.`}{" "}
        <span className="text-muted-foreground">
          You see nothing else about them: an approver of those APIs decides.
        </span>
      </p>
    </Notice>
  );
}

export function RequestsPage() {
  // The decisions this screen took and the controller has not applied yet.
  const [taken, setTaken] = useState<Record<string, Verb>>({});
  const [asked, setAsked] = useState<Decision>();
  const focus = useRestoreFocus();
  const { items, undecidable, readAt, error, failed, outdated, refetch } =
    useRequests((id) => taken[id] !== undefined);
  const { search, filter, setSearch, setFilter, clear } = useSelection();
  const selected = items && selectRequests(items, filter, search);
  const counts = items && countByFilter(items);

  /** The verb being applied, for a request that is still waiting for it. */
  function applying(id: string) {
    const request = items?.find((item) => item.id === id);
    return request?.state === "pending" && !request.statusReason
      ? taken[id]
      : undefined;
  }

  function decide(
    request: Schemas["AccessRequest"],
    verb: Verb,
    event: MouseEvent<HTMLElement>,
  ) {
    focus.remember(event);
    setAsked({ request, verb });
  }

  function content() {
    if (!items || !selected || !counts) {
      return error ? <Failure error={error} onRetry={refetch} /> : <Loading />;
    }
    return (
      <>
        {outdated && (
          <Outdated error={failed ? error : null} onRetry={refetch} />
        )}
        {undecidable > 0 && <Undecidable count={undecidable} />}
        {items.length === 0 ? (
          <EmptyState title="No requests yet">
            <p>
              When someone asks for access to an API you decide, the request
              appears here.
            </p>
          </EmptyState>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Input
                type="search"
                aria-label="Search requests"
                placeholder="Search by person, API, application or reason"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                className="max-w-xs min-w-48 flex-1 bg-card"
              />
              <div
                role="group"
                aria-label="Filter"
                className="flex max-w-full gap-2 overflow-x-auto p-1"
              >
                {filters.map(({ value, label }) => (
                  <Button
                    key={value}
                    variant="outline"
                    size="sm"
                    aria-pressed={filter === value}
                    onClick={() => setFilter(value)}
                    className={cn(
                      "h-9 shrink-0 rounded-full px-3.5 font-normal text-text-3",
                      filter === value &&
                        "border-foreground bg-foreground font-medium text-background hover:bg-foreground hover:text-background",
                    )}
                  >
                    {label}{" "}
                    <span className="ml-1.5 tabular-nums opacity-80">
                      {counts[value]}
                    </span>
                  </Button>
                ))}
              </div>
            </div>
            {selected.length > 0 ? (
              <RequestsTable
                items={selected}
                applying={applying}
                now={readAt}
                onDecide={decide}
              />
            ) : (
              <EmptyState
                title={
                  search.trim() ? "No requests match" : `No ${filter} requests`
                }
              >
                <Button
                  variant="outline"
                  size="sm"
                  className="mt-3 text-foreground"
                  onClick={() => (search.trim() ? clear() : setFilter("all"))}
                >
                  {search.trim()
                    ? "Clear search and filter"
                    : "Show all requests"}
                </Button>
              </EmptyState>
            )}
          </>
        )}
      </>
    );
  }

  return (
    <Page
      title="Requests"
      description={
        counts &&
        `${counts.pending === 0 ? "No requests" : counts.pending === 1 ? "1 request" : `${counts.pending} requests`} waiting for a decision. An approved request gives the application its Access: the person creates the Key.`
      }
    >
      {content()}
      <DecisionDialog
        decision={asked}
        onClose={() => setAsked(undefined)}
        onDecided={({ request, verb }) => {
          setTaken((current) => ({ ...current, [request.id]: verb }));
          setAsked(undefined);
        }}
        onCloseAutoFocus={focus.onCloseAutoFocus}
      />
    </Page>
  );
}
