// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { Link, useParams } from "react-router";

import type { Schemas } from "@/api/client";
import { explain } from "@/api/explain";
import { useRevokeKey } from "@/apis/use-access";
import { ApplicationDetail } from "@/applications/application-detail";
import {
  lookOf,
  needsYou,
  selectApplications,
  selectRequests,
} from "@/applications/look";
import { revokeFailure, withdrawFailure } from "@/applications/refusal";
import {
  useApplications,
  useMyRequests,
  useWithdrawRequest,
} from "@/applications/use-applications";
import { BackTo } from "@/components/back-to";
import { Notice } from "@/components/box";
import {
  ListAndDetail,
  ListGroup,
  ListHome,
  ListMessage,
  ListOutdated,
  ListPending,
  ListRow,
  ListSearch,
  Need,
  Needs,
  NoMatch,
} from "@/components/list-pane";
import { EmptyState, Page } from "@/components/page";
import { Button } from "@/components/ui/button";
import { expiryRemark } from "@/consumers/look";
import { atMoment, timeLeft } from "@/hooks/dates";
import { useListSearch } from "@/hooks/use-list-search";

type Application = Schemas["Application"];
type Request = Schemas["AccessRequest"];

/** What to do when there is nothing yet, and why an application may be missing. */
const NothingYet = () => (
  <>
    <p>
      Ask for access to an API in{" "}
      <Link
        to="/apis"
        className="font-medium text-primary underline underline-offset-4"
      >
        the catalog
      </Link>
      . When a request is approved, its application is here: create your first
      Key then.
    </p>
    <p>
      Applications are tied to the email of your login. If your email changed,
      they are not listed: ask an Operator to assign them to your new email.
    </p>
  </>
);

function Home({ applications }: { applications: Application[] }) {
  const count = applications.length;
  const waiting = applications.filter(needsYou);
  if (count === 0) {
    return (
      <ListHome title="No applications yet.">
        <div className="-mt-5 flex max-w-[60ch] flex-col gap-3 text-lg text-pretty text-text-2">
          <NothingYet />
        </div>
      </ListHome>
    );
  }
  return (
    <ListHome
      title={
        count === 1
          ? "You have 1 application."
          : `You have ${count} applications.`
      }
    >
      <p className="-mt-5 max-w-[60ch] text-lg text-pretty text-text-2">
        Open one to see the APIs it can call and its Keys. A Key is shown once,
        when you create it.
      </p>
      {waiting.length > 0 && (
        <Needs outdated={false}>
          {waiting.map((application) => {
            const { gate, word } = lookOf(application);
            const { name, accesses, keys } = application;
            const apis = accesses.map(({ apiName }) => apiName).join(", ");
            const ending = keys.find(({ expiringSoon }) => expiringSoon);
            return (
              <Need
                key={name}
                to={`/applications/${name}`}
                gate={gate}
                name={name}
                word={
                  gate === "error"
                    ? "in error"
                    : gate === "draft"
                      ? word.replace(/^./, (first) => first.toLowerCase())
                      : "a Key expires soon"
                }
              >
                {keys.length === 0
                  ? `It has access to ${apis}: create your first Key.`
                  : gate === "error"
                    ? "A Key or an access is not accepted yet. If it does not recover, ask an Operator."
                    : gate === "draft"
                      ? "Every Key has expired: replace one to call the APIs again."
                      : ending?.expiresAt &&
                        `The Key ${ending.prefix}… expires on ${atMoment(ending.expiresAt)}, ${timeLeft(ending.expiresAt)}. Replace it, and move your application to the new one.`}
              </Need>
            );
          })}
        </Needs>
      )}
    </ListHome>
  );
}

/** The applications of the person and, next to them, the one that is open. */
export function ApplicationsPage() {
  const { applicationName } = useParams();
  const onList = applicationName === undefined;
  const { applications, error, failed, outdated, refetch } = useApplications();
  const mine = useMyRequests();
  const revoke = useRevokeKey();
  const withdraw = useWithdrawRequest();
  const [search, setSearch] = useListSearch(onList);
  // Withdrawals accepted by the server and not applied yet: they still read as
  // pending until the controller confirms them.
  const [withdrawn, setWithdrawn] = useState<ReadonlySet<string>>(new Set());

  const requests: Request[] = mine.requests ?? [];
  const known = (name: string) =>
    applications?.some((application) => application.name === name);

  function list() {
    if (!applications) {
      return (
        <ListPending what="applications" error={error} onRetry={refetch} />
      );
    }
    const yours = selectApplications(applications, search);
    const found = selectRequests(requests, search);
    const groups = [
      {
        title: "Waiting for an answer",
        word: "Pending",
        gate: "waiting" as const,
        items: found.filter(({ state }) => state === "pending"),
      },
      {
        title: "Rejected",
        word: "Rejected",
        gate: "error" as const,
        items: found.filter(({ state }) => state === "rejected"),
      },
    ].filter(({ items }) => items.length > 0);
    const some = applications.length + requests.length > 0;
    return (
      <>
        {outdated && (
          <ListOutdated error={failed ? error : null} onRetry={refetch} />
        )}
        {some && (
          <ListSearch
            label="Find an application"
            value={search}
            onChange={setSearch}
          />
        )}
        {applications.length === 0 && !search.trim() && (
          <ListMessage role="status">
            <p className="font-medium">No applications yet.</p>
            <NothingYet />
          </ListMessage>
        )}
        {yours.length > 0 && (
          <ListGroup title="Yours">
            {yours.map((application) => (
              <ListRow
                key={application.name}
                to={`/applications/${application.name}`}
                current={application.name === applicationName}
                name={application.name}
                {...lookOf(application)}
              >
                {application.accesses
                  .map(({ apiName }) => apiName)
                  .join(", ") || "No API yet"}
                {expiryRemark(application.keys)}
              </ListRow>
            ))}
          </ListGroup>
        )}
        {groups.map(({ title, word, gate, items }) => (
          <ListGroup key={title} title={title}>
            {items.map((request) => (
              <ListRow
                key={request.id}
                to={`/applications/${request.application}`}
                // Its application, once it exists, is the one that is open.
                current={
                  request.application === applicationName &&
                  !known(request.application)
                }
                name={request.apiName}
                gate={gate}
                word={withdrawn.has(request.id) ? "Withdrawing" : word}
              >
                For {request.application}
              </ListRow>
            ))}
          </ListGroup>
        ))}
        {mine.error && !mine.requests && (
          <ListMessage role="alert">
            <p>
              <strong className="font-semibold">
                Your requests could not be read.
              </strong>{" "}
              {explain(mine.error)}
            </p>
            <Button variant="outline" onClick={mine.refetch}>
              Try again
            </Button>
          </ListMessage>
        )}
        {some && yours.length + found.length === 0 && (
          <NoMatch
            what="application"
            search={search}
            onClear={() => setSearch("")}
          />
        )}
      </>
    );
  }

  function detail(name: string) {
    const application = applications?.find((item) => item.name === name);
    const asked = requests.filter((item) => item.application === name);
    const above = <BackTo to="/applications">My applications</BackTo>;
    if (!application && asked.length === 0) {
      return (
        <Page title={name} above={above}>
          {applications && (mine.requests ?? mine.error) && (
            <EmptyState title="You have no application with this name">
              <NothingYet />
            </EmptyState>
          )}
        </Page>
      );
    }
    return (
      <ApplicationDetail
        key={name}
        name={name}
        application={application}
        requests={asked}
        above={above}
        withdrawing={withdrawn}
        onWithdraw={(requestId) => {
          withdraw.reset();
          withdraw.mutate(requestId, {
            onSuccess: () => setWithdrawn((now) => new Set(now).add(requestId)),
          });
        }}
        revoking={revoke.isPending ? revoke.variables.keyId : undefined}
        onRevoke={(keyId) => {
          revoke.reset();
          revoke.mutate({ consumerName: name, keyId });
        }}
      >
        {revoke.isError && revoke.variables.consumerName === name && (
          <Notice tone="error" role="alert" title="The Key was not revoked">
            <p>{revokeFailure(revoke.error)}</p>
          </Notice>
        )}
        {withdraw.isError &&
          asked.some(({ id }) => id === withdraw.variables) && (
            <Notice
              tone="error"
              role="alert"
              title="The request was not withdrawn"
            >
              <p>{withdrawFailure(withdraw.error)}</p>
            </Notice>
          )}
      </ApplicationDetail>
    );
  }

  return (
    <ListAndDetail
      title="My applications"
      label="List of your applications"
      onList={onList}
      list={list()}
    >
      {onList
        ? applications && <Home applications={applications} />
        : detail(applicationName)}
    </ListAndDetail>
  );
}
