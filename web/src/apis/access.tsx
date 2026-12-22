// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import { GrantAccess } from "@/apis/grant-access";
import { IssueKey } from "@/apis/issue-key";
import { ReasonDetails } from "@/apis/reasons";
import { useAccessChanges } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { StatusMark } from "@/components/status-mark";
import { EmptyState } from "@/components/page";
import { KeyChip, RevokingNote } from "@/consumers/key-chip";
import { RevokeKey } from "@/consumers/revoke-key";
import type { Gate } from "@/session/permissions";

type Access = Schemas["Access"];
type Key = Schemas["Key"];

const kinds = {
  active: "ready",
  waiting: "waiting",
  error: "error",
  removing: "waiting",
  revoking: "waiting",
} as const;

const words = {
  active: "Active",
  waiting: "Waiting",
  error: "Error",
  removing: "Removing",
  revoking: "Revoking",
} as const;

export function Status({ status }: { status: keyof typeof words }) {
  return <StatusMark kind={kinds[status]}>{words[status]}</StatusMark>;
}

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

export function KeyRow({
  consumerName,
  item,
  revoking,
  onRevoke,
  action,
}: {
  consumerName: string;
  item: Key;
  revoking: boolean;
  onRevoke: () => void;
  /** Who revokes: the default is an Operator, `owner` the application's owner. */
  action?: Gate;
}) {
  const gone = item.status === "revoking" || revoking;
  return (
    <li className="flex flex-wrap items-start justify-between gap-3 border-t px-5 py-3 text-[13px]">
      <div className="flex min-w-0 flex-col gap-1">
        <span className="break-all">
          <KeyChip prefix={item.prefix} status={item.status} />
          {item.note && (
            <span className="text-muted-foreground"> · {item.note}</span>
          )}
        </span>
        <span className="text-muted-foreground">
          Created {day.format(new Date(item.createdAt))}
          {item.createdBy && ` by ${item.createdBy}`}
        </span>
        {item.status === "revoking" && <RevokingNote />}
        {item.reason && item.status !== "active" && (
          <ReasonDetails reason={item.reason} />
        )}
      </div>
      <div className="flex items-center gap-3">
        <Status status={item.status} />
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

function ConsumerBox({
  api,
  access,
  changes,
}: {
  api: Schemas["Api"];
  access: Access;
  changes: ReturnType<typeof useAccessChanges>;
}) {
  const { consumerName } = access;
  const removing =
    access.status === "removing" ||
    (changes.removeAccess.isPending &&
      changes.removeAccess.variables === consumerName);
  return (
    <Box
      title={consumerName}
      aside={<Status status={access.status} />}
      footer={
        <>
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
                not accepted by it. The keys are not revoked: they keep working
                on the other APIs of {consumerName}, and on this one if you
                grant the Access again.
              </>
            }
            confirm="Remove Access"
            disabled={removing}
            onConfirm={() => changes.removeAccess.mutate(consumerName)}
          >
            {removing ? "Removing…" : "Remove access"}
          </Confirm>
        </>
      }
    >
      {access.reason && access.status !== "active" && (
        <div className="border-t px-5 py-3 text-[13px]">
          <ReasonDetails reason={access.reason} />
        </div>
      )}
      {access.keys.length === 0 ? (
        <p className="border-t px-5 py-3 text-[13px] text-muted-foreground">
          This Consumer has no key. Without one it cannot call the API.
        </p>
      ) : (
        <ul aria-label={`Keys of ${consumerName}`}>
          {access.keys.map((item) => (
            <KeyRow
              key={item.id}
              consumerName={consumerName}
              item={item}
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
    </Box>
  );
}

/** The Consumers that can call an API, each with its Keys. */
export function AccessTab({ api }: { api: Schemas["Api"] }) {
  const changes = useAccessChanges(api.name);
  const shown = api.deployedSpec ?? api.draft;
  return (
    <>
      <Box
        title="Access"
        description="Each Consumer calls this API with one of its keys. Changes take effect without a deploy."
        aside={
          <div className="flex flex-wrap gap-2">
            <GrantAccess api={api} />
            <IssueKey api={api}>Add key</IssueKey>
          </div>
        }
      />
      {shown.protection === "public" && (
        <Notice tone="info" role="status">
          <p>
            This API is public: it answers without a key. Accesses and keys take
            effect only once it is protected.
          </p>
        </Notice>
      )}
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
      {api.access.length === 0 ? (
        <EmptyState title="No Consumer has an Access">
          Add key creates a Consumer with its first key and an Access to this
          API. Grant access lets a Consumer that exists call it.
        </EmptyState>
      ) : (
        api.access.map((access) => (
          <ConsumerBox
            key={access.consumerName}
            api={api}
            access={access}
            changes={changes}
          />
        ))
      )}
    </>
  );
}
