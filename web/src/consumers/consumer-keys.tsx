// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { KeyRow, Status } from "@/apis/access";
import { ReasonDetails } from "@/apis/reasons";
import { useRevokeKey } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
import { Box, Notice } from "@/components/box";
import { Tag } from "@/components/tag";
import { countedKeys } from "@/consumers/counted-keys";
import { limitReached } from "@/consumers/look";

const link = "text-primary underline-offset-4 hover:underline";

/** The Keys of a Consumer: each is revoked on its own, after asking. */
export function KeysBox({ consumer }: { consumer: Schemas["Consumer"] }) {
  const revoke = useRevokeKey();
  const { name } = consumer;
  return (
    <>
      <Box
        title="Keys"
        description={
          limitReached(consumer)
            ? `Limit reached: ${countedKeys(consumer)} of ${consumer.maxKeys} Keys.`
            : undefined
        }
      >
        {consumer.keys.length === 0 ? (
          <p className="border-t px-(--row-x,0px) py-3 text-[13px] text-muted-foreground">
            This Consumer has no key. Without one it cannot call an API.
          </p>
        ) : (
          <ul aria-label={`Keys of ${name}`}>
            {consumer.keys.map((item) => (
              <KeyRow
                key={item.id}
                consumerName={name}
                item={item}
                place={{
                  apiNames: consumer.apis.map(({ apiName }) => apiName),
                }}
                held={
                  limitReached(consumer)
                    ? "The Key limit is reached: revoke a Key first."
                    : undefined
                }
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
        <div className="border-t pt-4">
          <p className="max-w-[70ch] text-sm text-pretty text-text-2">
            Replace makes a new Key while the old one still works: move the
            application to it, then revoke the old one. A Key is checked at the
            Gateway: the Backend does not see it.
          </p>
        </div>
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
      description="The APIs this Consumer may call. Accesses are granted and removed on the page of each API."
    >
      {consumer.apis.length === 0 ? (
        <p className="border-t px-(--row-x,0px) py-3 text-[13px] text-muted-foreground">
          No API has an Access for this Consumer yet.
        </p>
      ) : (
        <ul aria-label={`APIs of ${consumer.name}`}>
          {consumer.apis.map((item) => (
            <li
              key={item.apiName}
              className="flex flex-wrap items-start justify-between gap-3 border-t px-(--row-x,0px) py-3 text-[13px]"
            >
              <div className="flex min-w-0 flex-col gap-1">
                <Link
                  to={`/apis/${item.apiName}`}
                  className={`${link} py-1 font-medium break-all`}
                >
                  {item.apiName}
                </Link>
                {item.environment && (
                  <span>
                    <Tag tone="neutral">{item.environment}</Tag>
                  </span>
                )}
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
