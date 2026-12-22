// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { useRevokeKey } from "@/apis/use-access";
import { ApplicationsTable } from "@/applications/applications-table";
import { revokeFailure, withdrawFailure } from "@/applications/refusal";
import { RequestsTable } from "@/applications/requests-table";
import {
  useApplications,
  useMyRequests,
  useWithdrawRequest,
} from "@/applications/use-applications";
import { Notice } from "@/components/box";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";

const link = "text-primary underline-offset-4 hover:underline";

function Loading() {
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading your applications…</span>
      {[0, 1, 2].map((row) => (
        <Skeleton key={row} className="h-16 rounded-lg" />
      ))}
    </div>
  );
}

function Retry({ onRetry }: { onRetry: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      className="text-foreground"
      onClick={onRetry}
    >
      Try again
    </Button>
  );
}

function Failure({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <div role="alert">
      <EmptyState title="Your applications could not be read">
        <p className="mb-4 break-words">{explain(error)}</p>
        <Retry onRetry={onRetry} />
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
          ? `The list could not be read again: ${explain(error)} What is shown may be out of date.`
          : "What is shown may be out of date."}
      </p>
      <Retry onRetry={onRetry} />
    </div>
  );
}

/** What to do when there is nothing yet, and why an application may be missing. */
function NothingYet() {
  return (
    <EmptyState title="No applications yet">
      <p>
        Ask for access to an API in the{" "}
        <Link to="/apis" className={link}>
          catalog
        </Link>
        . When a request is approved, its application is here: create your first
        Key then.
      </p>
      <p className="mt-2">
        Applications are tied to the email of your login. If your email changed,
        they are not listed: ask an Operator to assign them to your new email.
      </p>
    </EmptyState>
  );
}

function Section({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <h2 id={id} className="text-base font-semibold tracking-tight">
        {title}
      </h2>
      {children}
    </section>
  );
}

export function ApplicationsPage() {
  const { applications, error, failed, outdated, refetch } = useApplications();
  const mine = useMyRequests();
  const revoke = useRevokeKey();
  const withdraw = useWithdrawRequest();
  // Withdrawals accepted by the server and not applied yet: they still read as
  // pending until the controller confirms them.
  const [withdrawn, setWithdrawn] = useState<ReadonlySet<string>>(new Set());

  const requests: Schemas["AccessRequest"][] | undefined = mine.requests;
  const pendingApis = (application: string) =>
    (requests ?? [])
      .filter(
        (item) =>
          item.state === "pending" &&
          item.application === application &&
          !withdrawn.has(item.id) &&
          !applications
            ?.find(({ name }) => name === application)
            ?.accesses.some(({ apiName }) => apiName === item.apiName),
      )
      .map(({ apiName }) => apiName);

  function content() {
    if (!applications) {
      return error ? <Failure error={error} onRetry={refetch} /> : <Loading />;
    }
    const nothing =
      applications.length === 0 &&
      requests !== undefined &&
      requests.length === 0;
    return (
      <>
        {outdated && (
          <Outdated error={failed ? error : null} onRetry={refetch} />
        )}
        {revoke.isError && (
          <Notice tone="error" role="alert" title="The Key was not revoked">
            <p>{revokeFailure(revoke.error)}</p>
          </Notice>
        )}
        {withdraw.isError && (
          <Notice
            tone="error"
            role="alert"
            title="The request was not withdrawn"
          >
            <p>{withdrawFailure(withdraw.error)}</p>
          </Notice>
        )}
        {nothing ? (
          <NothingYet />
        ) : (
          <>
            <Section title="Applications">
              {applications.length === 0 ? (
                <EmptyState title="No application yet">
                  Create your first Key once a request is approved. Applications
                  are tied to the email of your login: if it changed, ask an
                  Operator to assign them to your new email.
                </EmptyState>
              ) : (
                <ApplicationsTable
                  applications={applications}
                  pendingApis={pendingApis}
                  revoking={
                    revoke.isPending
                      ? {
                          application: revoke.variables.consumerName,
                          keyId: revoke.variables.keyId,
                        }
                      : undefined
                  }
                  onRevoke={(application, keyId) => {
                    revoke.reset();
                    revoke.mutate({ consumerName: application, keyId });
                  }}
                />
              )}
            </Section>
            <Section title="My requests">
              {!requests ? (
                mine.error ? (
                  <Notice
                    tone="error"
                    role="alert"
                    title="Your requests could not be read"
                  >
                    <p>{explain(mine.error)}</p>
                    <div>
                      <Retry onRetry={mine.refetch} />
                    </div>
                  </Notice>
                ) : (
                  <Skeleton className="h-16 rounded-lg" />
                )
              ) : requests.length === 0 ? (
                <p className="text-[13px] text-muted-foreground">
                  No request is waiting for a decision or was rejected.
                </p>
              ) : (
                <RequestsTable
                  requests={requests}
                  withdrawing={withdrawn}
                  onWithdraw={(requestId) => {
                    withdraw.reset();
                    withdraw.mutate(requestId, {
                      onSuccess: () =>
                        setWithdrawn((now) => new Set(now).add(requestId)),
                    });
                  }}
                />
              )}
            </Section>
          </>
        )}
      </>
    );
  }

  return (
    <Page
      title="My applications"
      description={
        applications &&
        "The applications you own, the APIs they can call and their Keys. A Key is shown once, when you create it."
      }
    >
      {content()}
    </Page>
  );
}
