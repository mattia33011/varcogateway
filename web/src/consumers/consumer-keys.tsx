// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { KeyRow, Status } from "@/apis/access";
import { IssueKey } from "@/apis/issue-key";
import { ReasonDetails } from "@/apis/reasons";
import { useRevokeKey } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { EditConsumer } from "@/consumers/edit-consumer";
import { KeyLimitText, OwnerText } from "@/consumers/ownership";

const link = "text-primary underline-offset-4 hover:underline";

/** The Keys of a Consumer: each is revoked on its own, after asking. */
export function KeysBox({ consumer }: { consumer: Schemas["Consumer"] }) {
  const revoke = useRevokeKey();
  const { name } = consumer;
  return (
    <>
      <Box
        title="Keys"
        description="A key is accepted by every protected API this Consumer has access to. The value is shown once, when the key is created."
        aside={
          <IssueKey
            consumerName={name}
            apiNames={consumer.apis.map(({ apiName }) => apiName)}
            disabled={consumer.deleting}
          >
            Create Key
          </IssueKey>
        }
      >
        {consumer.keys.length === 0 ? (
          <p className="border-t px-5 py-3 text-[13px] text-muted-foreground">
            This Consumer has no key. Without one it cannot call an API.
          </p>
        ) : (
          <ul aria-label={`Keys of ${name}`}>
            {consumer.keys.map((item) => (
              <KeyRow
                key={item.id}
                consumerName={name}
                item={item}
                revoking={
                  revoke.isPending && revoke.variables?.keyId === item.id
                }
                onRevoke={() =>
                  revoke.mutate({ consumerName: name, keyId: item.id })
                }
              />
            ))}
          </ul>
        )}
      </Box>
      {revoke.isError && (
        <Notice tone="error" role="alert" title="The key was not revoked">
          <p>{accessFailure(revoke.error)}</p>
        </Notice>
      )}
    </>
  );
}

/** The APIs a Consumer has access to, each with the state of its Access. */
export function ApisBox({ consumer }: { consumer: Schemas["Consumer"] }) {
  return (
    <Box
      title="APIs"
      description="The APIs this Consumer may call. Accesses are granted and removed on the Access tab of each API."
    >
      {consumer.apis.length === 0 ? (
        <p className="border-t px-5 py-3 text-[13px] text-muted-foreground">
          No API has an Access for this Consumer yet.
        </p>
      ) : (
        <ul aria-label={`APIs of ${consumer.name}`}>
          {consumer.apis.map((item) => (
            <li
              key={item.apiName}
              className="flex flex-wrap items-start justify-between gap-3 border-t px-5 py-3 text-[13px]"
            >
              <div className="flex min-w-0 flex-col gap-1">
                <Link
                  to={`/apis/${item.apiName}?tab=access`}
                  className={`${link} py-1 font-medium break-all`}
                >
                  {item.apiName}
                </Link>
                {item.reason && item.status !== "active" && (
                  <ReasonDetails reason={item.reason} />
                )}
              </div>
              <Status status={item.status} />
            </li>
          ))}
        </ul>
      )}
    </Box>
  );
}

/** Who owns a Consumer and how many Keys it may hold. */
export function OwnerBox({ consumer }: { consumer: Schemas["Consumer"] }) {
  return (
    <Box
      title="Owner and Key limit"
      description="A Consumer made by an Operator has no owner and no Key limit. The limit applies only once it has an owner."
      aside={<EditConsumer consumer={consumer} />}
    >
      <dl className="border-t text-[13px]">
        <div className="flex flex-wrap items-start justify-between gap-3 px-5 py-3">
          <dt className="font-medium">Owner</dt>
          <dd className="min-w-0">
            <OwnerText consumer={consumer} />
          </dd>
        </div>
        <div className="flex flex-wrap items-start justify-between gap-3 border-t px-5 py-3">
          <dt className="font-medium">Key limit</dt>
          <dd>
            <KeyLimitText consumer={consumer} />
          </dd>
        </div>
      </dl>
    </Box>
  );
}
