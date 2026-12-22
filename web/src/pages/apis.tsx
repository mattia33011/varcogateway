// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useSearchParams } from "react-router";

import { explain } from "@/api/explain";
import type { Schemas } from "@/api/client";
import { ApiList } from "@/apis/api-list";
import { CreateApi } from "@/apis/create-api";
import { ForeignPolicyBanner } from "@/apis/foreign-policy-banner";
import {
  countByFilter,
  needsAttention,
  parseFilter,
  selectApis,
} from "@/apis/list";
import { ListSummary } from "@/apis/list-summary";
import { ListToolbar } from "@/apis/list-toolbar";
import { foreignPolicies } from "@/apis/summary";
import { useApiList } from "@/apis/use-api-list";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

function summarize(apis: Schemas["ApiSummary"][], outdated: boolean) {
  const total = apis.length === 1 ? "1 API" : `${apis.length} APIs`;
  // From an outdated answer, no count of what is fine or not.
  if (outdated) {
    return `${total}.`;
  }
  const count = apis.filter(needsAttention).length;
  const attention =
    count === 0
      ? "none needs attention"
      : count === 1
        ? "1 needs attention"
        : `${count} need attention`;
  return `${total}, ${attention}.`;
}

/** Search and filter live in the address, so that going back finds them. */
function useListSelection() {
  const [params, setParams] = useSearchParams();

  function set(values: Record<string, string>) {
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
  }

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
          ? `The list could not be read again: ${explain(error)} Statuses may be out of date.`
          : "Statuses may be out of date."}
      </p>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

export function ApisPage() {
  const { apis, error, failed, outdated, refetch } = useApiList();
  const { search, filter, setSearch, setFilter, clear } = useListSelection();
  const selected = apis && selectApis(apis, filter, search);

  function content() {
    if (!apis || !selected) {
      return error ? <Failure error={error} onRetry={refetch} /> : <Loading />;
    }
    return (
      <>
        {outdated && (
          <Outdated error={failed ? error : null} onRetry={refetch} />
        )}
        {apis.length === 0 ? (
          <EmptyState
            title={outdated ? "No APIs at the last read" : "No APIs yet"}
          >
            <p>
              A draft only needs a name. It exposes nothing until you deploy it.
            </p>
            <div className="mt-4 flex justify-center">
              <CreateApi label="Create the first API" />
            </div>
          </EmptyState>
        ) : (
          <>
            <ListToolbar
              search={search}
              filter={filter}
              counts={countByFilter(apis)}
              onSearch={setSearch}
              onFilter={setFilter}
            />
            {selected.length > 0 ? (
              <ApiList apis={selected} outdated={outdated} />
            ) : (
              <NoMatch
                allFine={filter === "attention" && !search.trim()}
                outdated={outdated}
                onClear={clear}
              />
            )}
          </>
        )}
      </>
    );
  }

  return (
    <Page
      title="APIs"
      description={apis && summarize(apis, outdated)}
      actions={<CreateApi />}
    >
      <ListSummary apis={apis} failed={!apis && !!error} outdated={outdated} />
      {apis && <ForeignPolicyBanner items={foreignPolicies(apis)} />}
      {content()}
    </Page>
  );
}

function NoMatch({
  allFine,
  outdated,
  onClear,
}: {
  allFine: boolean;
  outdated: boolean;
  onClear: () => void;
}) {
  const nothing = outdated
    ? "Nothing needed attention at the last read"
    : "Nothing needs attention";
  return (
    <EmptyState title={allFine ? nothing : "No APIs match"}>
      <Button
        variant="outline"
        size="sm"
        className="mt-3 text-foreground"
        onClick={onClear}
      >
        {allFine ? "Show all APIs" : "Clear search and filter"}
      </Button>
    </EmptyState>
  );
}
