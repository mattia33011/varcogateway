// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useId, useState } from "react";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import { GrantAccess } from "@/apis/grant-access";
import { IssueKey } from "@/apis/issue-key";
import { ReasonDetails } from "@/apis/reasons";
import { useAccessChanges } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { StatusMark } from "@/components/status-mark";
import { Button } from "@/components/ui/button";
import { KeyChip, RevokingNote } from "@/consumers/key-chip";
import { ChangeExpiry } from "@/consumers/change-expiry";
import { Tag } from "@/components/tag";
import { useEnvironments } from "@/environments/use-environments";
import { ReplaceKey, type KeyPlace } from "@/consumers/replace-key";
import { lastUse } from "@/consumers/last-use";
import { RevokeKey } from "@/consumers/revoke-key";
import { atMoment, onDay, timeLeft } from "@/hooks/dates";
import type { Gate } from "@/session/permissions";

type Access = Schemas["Access"];
type Key = Schemas["Key"];

const kinds = {
  active: "ready",
  waiting: "waiting",
  error: "error",
  removing: "waiting",
  revoking: "waiting",
  expired: "draft",
} as const;

const words = {
  active: "Active",
  waiting: "Waiting",
  error: "Error",
  removing: "Removing",
  revoking: "Revoking",
  expired: "Expired",
} as const;

export function Status({ status }: { status: keyof typeof words }) {
  return <StatusMark kind={kinds[status]}>{words[status]}</StatusMark>;
}

/** When a Key ends, in the words of where it is in its life. */
function KeyEnd({ item }: { item: Key }) {
  const { expiresAt, expiringSoon, replacedBy, status } = item;
  return (
    <>
      {expiresAt && (
        <span
          className={expiringSoon ? "text-warning" : "text-muted-foreground"}
        >
          {status === "expired" ? "Expired on" : "Expires on"}{" "}
          {atMoment(expiresAt)}
          {expiringSoon && `, ${timeLeft(expiresAt)}`}
        </span>
      )}
      {replacedBy && (
        <span className="text-muted-foreground">
          Replaced by <code>{replacedBy.prefix}…</code> on{" "}
          {onDay(replacedBy.createdAt)}
          {(status === "active" || status === "waiting") && ", still works"}
        </span>
      )}
    </>
  );
}

export function KeyRow({
  consumerName,
  item,
  revoking,
  onRevoke,
  action,
  place = {},
  held,
}: {
  consumerName: string;
  item: Key;
  revoking: boolean;
  onRevoke: () => void;
  /** Who revokes: the default is an Operator, `owner` the application's owner. */
  action?: Gate;
  /** What a Key that replaces this one is for. */
  place?: KeyPlace;
  /** Why no Key can be made now. */
  held?: string | undefined;
}) {
  const gone = item.status === "revoking" || revoking;
  const used = lastUse(item);
  const environments = useEnvironments();
  return (
    <li
      tabIndex={-1}
      className="flex flex-wrap items-start justify-between gap-3 border-t px-(--row-x,0px) py-3 text-[13px] outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <div className="flex min-w-0 flex-col gap-1">
        <span className="break-all">
          <KeyChip prefix={item.prefix} status={item.status} />
          {item.note && (
            <span className="text-muted-foreground"> · {item.note}</span>
          )}
          {(item.environment || environments.length > 0) && (
            <>
              {" "}
              <Tag tone="neutral">{item.environment ?? "All environments"}</Tag>
            </>
          )}
        </span>
        <span className="text-muted-foreground">
          Created {onDay(item.createdAt)}
          {item.createdBy && ` by ${item.createdBy}`}
        </span>
        {used && <span className="text-muted-foreground">{used}</span>}
        <KeyEnd item={item} />
        {item.status === "revoking" && <RevokingNote />}
        {item.reason && item.status !== "active" && (
          <ReasonDetails reason={item.reason} />
        )}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <span className="mr-1">
          <Status status={item.status} />
        </span>
        <ReplaceKey
          consumerName={consumerName}
          item={item}
          offered={!gone && !item.replacedBy}
          place={place}
          action={action}
          held={held}
        />
        {!gone && item.status !== "expired" && (
          <ChangeExpiry
            consumerName={consumerName}
            item={item}
            action={action}
          />
        )}
        <RevokeKey
          consumerName={consumerName}
          item={item}
          revoking={gone}
          onRevoke={onRevoke}
          {...(action && { action })}
        />
      </div>
    </li>
  );
}

/** Something about the Access or a Key needs a look: it is shown at once. */
const settled = (access: Access) =>
  access.status === "active" &&
  access.keys.every((key) => key.status === "active" && !key.expiringSoon);

/** A Consumer in one line; its Keys, and what can be done, under Manage. */
function ConsumerRow({
  api,
  access,
  changes,
}: {
  api: Schemas["Api"];
  access: Access;
  changes: ReturnType<typeof useAccessChanges>;
}) {
  const id = useId();
  const { consumerName, keys } = access;
  const [chosen, setChosen] = useState<boolean>();
  const open = chosen ?? !settled(access);
  const removing =
    access.status === "removing" ||
    (changes.removeAccess.isPending &&
      changes.removeAccess.variables === consumerName);
  return (
    <section aria-labelledby={id} className="border-t">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1 py-2.5">
        <h3
          id={id}
          className="min-w-0 flex-[1_1_160px] font-sans text-base font-semibold tracking-normal"
        >
          <Link
            to={`/consumers/${consumerName}`}
            className="inline-block min-h-6 wrap-anywhere hover:underline"
          >
            {consumerName}
          </Link>
        </h3>
        {!open && (
          <span className="flex flex-[1_1_120px] flex-wrap items-center gap-2 text-[13px] text-text-3">
            {keys[0] ? (
              <KeyChip prefix={keys[0].prefix} status={keys[0].status} />
            ) : (
              "No Key yet"
            )}
            {keys.length > 1 && `and ${keys.length - 1} more`}
          </span>
        )}
        <Status status={access.status} />
        <Button
          variant="ghost"
          className="-mr-4 md:-mr-[18px] max-md:ml-auto"
          aria-label={`Manage ${consumerName}`}
          aria-expanded={open}
          onClick={() => setChosen(!open)}
        >
          Manage
        </Button>
      </div>
      {access.reason && access.status !== "active" && (
        <div className="max-w-[70ch] pb-3 text-[13px]">
          <ReasonDetails reason={access.reason} />
        </div>
      )}
      {open && (
        <div className="pb-4 pl-4 md:pl-6">
          {keys.length === 0 ? (
            <p className="border-t py-3 text-[13px] text-text-3">
              This Consumer has no key. Without one it cannot call the API.
            </p>
          ) : (
            <ul aria-label={`Keys of ${consumerName}`}>
              {keys.map((item) => (
                <KeyRow
                  key={item.id}
                  consumerName={consumerName}
                  item={item}
                  place={{ api }}
                  revoking={
                    changes.revoke.isPending &&
                    changes.revoke.variables?.keyId === item.id
                  }
                  onRevoke={() =>
                    changes.revoke.mutate({ consumerName, keyId: item.id })
                  }
                />
              ))}
            </ul>
          )}
          <div className="flex flex-wrap items-center gap-3 border-t pt-3">
            <IssueKey api={api} consumerName={consumerName} variant="outline">
              New key
            </IssueKey>
            <Confirm
              action="apis.manageAccess"
              label={`Remove access of ${consumerName}`}
              title={`Remove the Access of ${consumerName}?`}
              description={
                <>
                  {consumerName} can no longer call {api.name}, and its keys are
                  not accepted by it. The keys are not revoked: they keep
                  working on the other APIs of {consumerName}, and on this one
                  if you grant the Access again.
                </>
              }
              confirm="Remove Access"
              disabled={removing}
              onConfirm={() => changes.removeAccess.mutate(consumerName)}
            >
              {removing ? "Removing…" : "Remove access"}
            </Confirm>
          </div>
        </div>
      )}
    </section>
  );
}

/** The Consumers that can call an API, each with its Keys. */
export function AccessSection({ api }: { api: Schemas["Api"] }) {
  const changes = useAccessChanges(api.name);
  const open = (api.deployedSpec ?? api.draft).protection === "public";
  const unplaced = useEnvironments().length > 0 && !api.environment;
  return (
    <Box
      title="Who has a Key"
      description={
        open
          ? "This API is public: it answers without a key. Accesses and keys take effect only once it is protected."
          : api.access.length === 0
            ? "Nobody yet. Add key creates a Consumer with its first Key. Grant access lets a Consumer that exists call this API."
            : undefined
      }
      aside={
        <div className="flex flex-wrap gap-2">
          <GrantAccess api={api} />
          <IssueKey
            api={api}
            variant="outline"
            {...(unplaced && {
              disabled: true,
              reason: "Choose a Gateway first: it decides the environment.",
            })}
          >
            Add key
          </IssueKey>
        </div>
      }
    >
      {changes.removeAccess.isError && (
        <Notice tone="error" role="alert" title="The Access was not removed">
          <p>{accessFailure(changes.removeAccess.error)}</p>
        </Notice>
      )}
      {changes.revoke.isError && (
        <Notice tone="error" role="alert" title="The key was not revoked">
          <p>{accessFailure(changes.revoke.error)}</p>
        </Notice>
      )}
      {api.access.map((access) => (
        <ConsumerRow
          key={access.consumerName}
          api={api}
          access={access}
          changes={changes}
        />
      ))}
    </Box>
  );
}
