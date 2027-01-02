// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLinkIcon, RefreshCwIcon } from "lucide-react";

import { ApiError, type Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { checkForUpdates, meQuery, releasesQuery } from "@/api/queries";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Tag } from "@/components/tag";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { atMoment, onDay } from "@/hooks/dates";
import { ReleaseMarkdown } from "@/releases/release-notes";

function formatVersion(version: string) {
  return /^\d/.test(version) ? `v${version}` : version;
}

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-4">
      <span className="sr-only">Loading release notes…</span>
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-32 rounded-lg" />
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
            ? "You do not have permission to read release notes"
            : "Release notes could not be read"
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

function ReleaseCard({
  note,
  currentVersion,
  latestVersion,
}: {
  note: Schemas["ReleaseNote"];
  currentVersion: string;
  latestVersion?: string | undefined;
}) {
  const isCurrent = note.version === currentVersion;
  const isLatest = latestVersion === note.version;
  return (
    <article className="flex flex-col gap-4 rounded-lg border bg-card p-5">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="font-mono text-lg font-semibold tracking-[-0.015em]">
              {formatVersion(note.version)}
            </h2>
            {isCurrent && <Tag tone="neutral">Current</Tag>}
            {isLatest && <Tag tone="pending">Update available</Tag>}
            {note.prerelease && <Tag tone="caution">Prerelease</Tag>}
          </div>
          {note.title && note.title !== `Varco ${note.version}` && (
            <p className="text-sm font-medium text-foreground">{note.title}</p>
          )}
          {note.publishedAt && (
            <p className="text-xs text-muted-foreground">
              Published {onDay(note.publishedAt)}
            </p>
          )}
        </div>
        <a
          href={note.url}
          target="_blank"
          rel="noreferrer"
          className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-input bg-card px-3 py-1.5 text-xs font-medium text-foreground transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
        >
          View on GitHub
          <ExternalLinkIcon aria-hidden className="size-3.5" />
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </header>
      {note.body.trim() ? (
        <ReleaseMarkdown body={note.body} />
      ) : (
        <p className="text-sm text-muted-foreground">
          No release notes were published for this version.
        </p>
      )}
    </article>
  );
}

export function ReleasesPage() {
  const queryClient = useQueryClient();
  const query = useQuery(releasesQuery);
  const check = useMutation({
    mutationFn: () => checkForUpdates(),
    onSuccess: (fresh) => {
      queryClient.setQueryData(releasesQuery.queryKey, fresh);
      void queryClient.invalidateQueries({ queryKey: meQuery.queryKey });
    },
  });
  const data = query.data;
  const checking = check.isPending || query.isFetching;

  function content() {
    if (!data) {
      return query.error ? (
        <Failure error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <Loading />
      );
    }

    return (
      <div className="flex flex-col gap-5">
        {check.error && (
          <Notice
            tone="warning"
            title="Could not check for updates"
            role="alert"
          >
            <p className="text-sm text-text-2">{explain(check.error)}</p>
          </Notice>
        )}
        {data.latestVersion && (
          <Notice
            tone="info"
            title={`Varco ${data.latestVersion} is available`}
            role="status"
          >
            <p className="text-sm text-text-2">
              You are running {formatVersion(data.currentVersion)}. Upgrade with
              Helm when ready.
            </p>
          </Notice>
        )}
        {data.stale && (
          <Notice
            tone="warning"
            title="Release notes could not be refreshed"
            role="status"
          >
            <p className="text-sm text-text-2">
              {data.updatedAt
                ? `Showing cached notes from ${atMoment(data.updatedAt)}. Varco retries automatically.`
                : "GitHub Releases could not be reached yet. Varco retries automatically."}
            </p>
          </Notice>
        )}
        {!data.enabled ? (
          <EmptyState title="Update checks are disabled">
            <p>
              This instance runs{" "}
              <span className="font-mono">
                {formatVersion(data.currentVersion)}
              </span>
              . Enable <code>config.updates.check</code> on a released version
              to fetch release notes automatically.
            </p>
          </EmptyState>
        ) : data.items.length === 0 ? (
          <EmptyState title="No release notes available yet">
            <p>
              {data.stale
                ? "Varco could not reach GitHub Releases. Check outbound access or try again later."
                : "Published GitHub Releases appear here after Varco reads them."}
            </p>
          </EmptyState>
        ) : (
          <>
            {data.updatedAt && (
              <p className="text-xs text-muted-foreground">
                Running{" "}
                <span className="font-mono">
                  {formatVersion(data.currentVersion)}
                </span>{" "}
                · Cached from GitHub {atMoment(data.updatedAt)}
              </p>
            )}
            <div className="flex flex-col gap-4">
              {data.items.map((note) => (
                <ReleaseCard
                  key={note.version}
                  note={note}
                  currentVersion={data.currentVersion}
                  latestVersion={data.latestVersion}
                />
              ))}
            </div>
          </>
        )}
      </div>
    );
  }

  return (
    <Page
      title="Release notes"
      description="Published versions of Varco, cached periodically by the server from GitHub Releases."
      actions={
        data?.enabled !== false && (
          <Button
            variant="outline"
            disabled={checking}
            onClick={() => check.mutate()}
          >
            <RefreshCwIcon
              aria-hidden
              className={check.isPending ? "animate-spin" : undefined}
            />
            {check.isPending ? "Checking…" : "Check for updates"}
          </Button>
        )
      }
    >
      {content()}
    </Page>
  );
}
