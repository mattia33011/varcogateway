// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { cn } from "cn";
import { useSearchParams } from "react-router";

import { explain } from "@/api/explain";
import { CatalogTable } from "@/catalog/catalog-table";
import {
  countByFilter,
  filters,
  parseFilter,
  selectApis,
} from "@/catalog/list";
import { useCatalog } from "@/catalog/use-catalog";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";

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
      set({ filter: filter === "all" ? "" : filter }),
    clear: () => set({ q: "", filter: "" }),
  };
}

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading APIs…</span>
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-16 rounded-lg" />
      ))}
    </div>
  );
}

function Failure({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <div role="alert">
      <EmptyState title="The APIs could not be read">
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
          ? `The list could not be read again: ${explain(error)} Your access may be out of date.`
          : "Your access may be out of date."}
      </p>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

export function CatalogPage() {
  const { apis, error, failed, outdated, refetch } = useCatalog();
  const { search, filter, setSearch, setFilter, clear } = useSelection();
  const [sent, setSent] = useState<{ api: string; application: string }>();
  const selected = apis && selectApis(apis, filter, search);
  const counts = apis && countByFilter(apis);

  function content() {
    if (!apis || !selected || !counts) {
      return error ? <Failure error={error} onRetry={refetch} /> : <Loading />;
    }
    return (
      <>
        {outdated && (
          <Outdated error={failed ? error : null} onRetry={refetch} />
        )}
        {apis.length === 0 ? (
          <EmptyState title="No APIs to show yet">
            <p>
              You see the APIs that are deployed and that your permissions name.
              When one is, it appears here.
            </p>
          </EmptyState>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-3">
              <Input
                type="search"
                aria-label="Search APIs"
                placeholder="Search by name or address"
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
              <CatalogTable
                apis={selected}
                onSent={(api, application) => setSent({ api, application })}
              />
            ) : (
              <EmptyState title="No APIs match">
                <Button
                  variant="outline"
                  size="sm"
                  className="mt-3 text-foreground"
                  onClick={clear}
                >
                  Clear search and filter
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
      title="APIs"
      description={
        apis &&
        `${apis.length === 1 ? "1 API" : `${apis.length} APIs`} you can see. Ask for access to get a Key for your application.`
      }
    >
      {sent && (
        <Notice tone="info" role="status" title="Request sent">
          <p>
            An approver will decide on{" "}
            <span className="font-mono">{sent.application}</span> for{" "}
            <span className="font-mono">{sent.api}</span>. Its state is in the
            Your access column.
          </p>
        </Notice>
      )}
      {content()}
    </Page>
  );
}
