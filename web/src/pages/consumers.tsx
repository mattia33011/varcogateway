// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { explain } from "@/api/explain";
import { ConsumerList } from "@/consumers/consumer-list";
import { CreateConsumer } from "@/consumers/create-consumer";
import { useConsumerList } from "@/consumers/use-consumers";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading Consumers…</span>
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-16 rounded-lg" />
      ))}
    </div>
  );
}

function Failure({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <div role="alert">
      <EmptyState title="The Consumers could not be read">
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

export function ConsumersPage() {
  const { consumers, error, failed, outdated, refetch } = useConsumerList();

  function content() {
    if (!consumers) {
      return error ? <Failure error={error} onRetry={refetch} /> : <Loading />;
    }
    return (
      <>
        {outdated && (
          <Outdated error={failed ? error : null} onRetry={refetch} />
        )}
        {consumers.length === 0 ? (
          <EmptyState
            title={
              outdated ? "No Consumers at the last read" : "No Consumers yet"
            }
          >
            <p>
              Create one with New Consumer, or add a key to an API: that creates
              a Consumer with its first key and an Access.
            </p>
            <div className="mt-4">
              <CreateConsumer label="Create the first Consumer" />
            </div>
          </EmptyState>
        ) : (
          <ConsumerList consumers={consumers} outdated={outdated} />
        )}
      </>
    );
  }

  return (
    <Page
      title="Consumers"
      description={
        consumers &&
        `${consumers.length === 1 ? "1 Consumer" : `${consumers.length} Consumers`}. The applications that call your APIs.`
      }
      actions={<CreateConsumer />}
    >
      {content()}
    </Page>
  );
}
