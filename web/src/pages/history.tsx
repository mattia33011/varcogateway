// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { RefreshCwIcon } from "lucide-react";
import { useState } from "react";
import { useSearchParams } from "react-router";

import { ApiError } from "@/api/client";
import { explain } from "@/api/explain";
import type { HistoryFilter } from "@/api/queries";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { resourceTypeLabels, type ResourceType } from "@/history/entry";
import { HistoryFilterForm } from "@/history/history-filter";
import { HistoryList } from "@/history/history-list";
import { useHistory } from "@/history/use-history";

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading the history…</span>
      {[0, 1, 2, 3].map((row) => (
        <Skeleton key={row} className="h-14 rounded-lg" />
      ))}
    </div>
  );
}

function Failure({ error, onRetry }: { error: Error; onRetry: () => void }) {
  const forbidden = error instanceof ApiError && error.status === 403;
  return (
    <div role="alert">
      <EmptyState
        title={
          forbidden
            ? "You do not have permission to read the history"
            : "The history could not be read"
        }
      >
        <p className="break-words">{explain(error)}</p>
        {!forbidden && (
          <Button
            variant="outline"
            size="sm"
            className="mt-4 text-foreground"
            onClick={onRetry}
          >
            Try again
          </Button>
        )}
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
          ? `The history could not be read again: ${explain(error)} It may be out of date.`
          : "The history may be out of date."}
      </p>
      <Button variant="outline" size="sm" onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

/** The resource named in the address, as the page of an API links to it. */
function named(params: URLSearchParams): HistoryFilter {
  const type = params.get("resourceType");
  return {
    resourceType:
      type && type in resourceTypeLabels ? (type as ResourceType) : undefined,
    resourceName: params.get("resourceName") ?? undefined,
  };
}

export function HistoryPage() {
  const [params] = useSearchParams();
  const [filter, setFilter] = useState(() => named(params));
  const history = useHistory(filter);
  const { entries } = history;
  const filtered = Boolean(filter.resourceType || filter.resourceName);

  function content() {
    if (!entries) {
      return history.error ? (
        <Failure error={history.error} onRetry={history.refetch} />
      ) : (
        <Loading />
      );
    }
    return (
      <>
        {history.outdated && (
          <Outdated
            error={history.failed ? history.error : null}
            onRetry={history.refetch}
          />
        )}
        {entries.length === 0 ? (
          <EmptyState
            title={
              filtered ? "No entry matches this filter" : "Nothing recorded yet"
            }
          >
            {filtered
              ? "Change or clear the filter."
              : "Actions done through the panel, and logins, appear here."}
          </EmptyState>
        ) : (
          <HistoryList entries={entries} />
        )}
        <div aria-live="polite" className="flex">
          {history.hasMore ? (
            <Button
              variant="outline"
              disabled={history.loadingMore}
              onClick={history.loadMore}
            >
              {history.loadingMore ? "Loading…" : "Load more"}
            </Button>
          ) : (
            entries.length > 0 && (
              <p className="text-[13px] text-muted-foreground">
                This is the whole history{filtered ? " for this filter" : ""}.
              </p>
            )
          )}
        </div>
      </>
    );
  }

  return (
    <Page
      title="History"
      description={
        <>
          What was done in this panel, and who signed in. Changes made with{" "}
          <code>kubectl</code> or git are not here.
        </>
      }
      actions={
        <Button
          variant="outline"
          disabled={history.refreshing}
          onClick={history.refetch}
        >
          <RefreshCwIcon aria-hidden />
          Refresh
        </Button>
      }
    >
      <HistoryFilterForm applied={filter} onApply={setFilter} />
      {content()}
    </Page>
  );
}
