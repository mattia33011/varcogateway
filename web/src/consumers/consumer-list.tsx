// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { Status } from "@/apis/access";
import { IssueKey } from "@/apis/issue-key";
import { useRevokeKey } from "@/apis/use-access";
import { accessFailure } from "@/apis/writes";
import { Notice } from "@/components/box";
import { focusRing } from "@/components/ui/focus";
import { ConsumerStateLabel } from "@/consumers/consumer-state";
import { EditConsumer } from "@/consumers/edit-consumer";
import { KeyChip, RevokingNote } from "@/consumers/key-chip";
import { KeyLimitText, OwnerText } from "@/consumers/ownership";
import { RevokeKey } from "@/consumers/revoke-key";
import { SideNotes } from "@/consumers/side-notes";
import { stateOf } from "@/consumers/state";

const link = "text-primary underline-offset-4 hover:underline";

/** The first letter of the name, in the colors of the design. */
const Avatar = ({ name }: { name: string }) => (
  <span
    aria-hidden
    className="flex size-9 shrink-0 items-center justify-center rounded-full bg-avatar font-display text-sm font-semibold text-badge-protected-foreground uppercase"
  >
    {name.slice(0, 1)}
  </span>
);

function KeysCell({
  consumer,
  revoking,
  onRevoke,
}: {
  consumer: Schemas["Consumer"];
  revoking: (keyId: string) => boolean;
  onRevoke: (keyId: string) => void;
}) {
  const { name, keys } = consumer;
  if (keys.length === 0) {
    return <span className="text-[13px] text-muted-foreground">No Key</span>;
  }
  return (
    <ul aria-label={`Keys of ${name}`} className="flex flex-col gap-2">
      {keys.map((item) => (
        <li key={item.id} className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <KeyChip prefix={item.prefix} status={item.status} />
            {item.status === "active" ? (
              <span className="sr-only">Active</span>
            ) : (
              <Status status={item.status} />
            )}
            <RevokeKey
              consumerName={name}
              item={item}
              revoking={item.status === "revoking" || revoking(item.id)}
              onRevoke={() => onRevoke(item.id)}
            />
          </div>
          {item.status === "revoking" && <RevokingNote />}
        </li>
      ))}
    </ul>
  );
}

function ApisCell({ consumer }: { consumer: Schemas["Consumer"] }) {
  const { apis, name } = consumer;
  if (apis.length === 0) {
    return (
      <span className="text-[13px] text-muted-foreground">No Access yet</span>
    );
  }
  return (
    <ul aria-label={`APIs of ${name}`} className="flex flex-col gap-1">
      {apis.map(({ apiName, status }) => (
        <li key={apiName} className="flex flex-wrap items-center gap-x-3">
          <Link
            to={`/apis/${apiName}?tab=access`}
            className={`${link} py-0.5 font-mono text-[12.5px] break-all`}
          >
            {apiName}
          </Link>
          {status !== "active" && <Status status={status} />}
        </li>
      ))}
    </ul>
  );
}

const head =
  "border-b px-4 py-3 text-left text-xs font-medium tracking-wider text-muted-foreground uppercase";
const cell =
  "border-b border-hairline px-4 py-3.5 align-top [tbody>tr:last-child_&]:border-b-0";

// The contract has no date of the last change of a Consumer: the table has no
// such column, rather than one made up.
export function ConsumerList({
  consumers,
  outdated,
}: {
  consumers: Schemas["Consumer"][];
  outdated: boolean;
}) {
  const revoke = useRevokeKey();
  return (
    <>
      <div
        role="region"
        aria-label="Consumers table"
        tabIndex={0}
        // Positioned, so that the hidden texts of the cells (sr-only) are clipped with
        // the table, not left to widen the page.
        className={`relative overflow-x-auto rounded-xl border bg-card ${focusRing}`}
      >
        <table className="w-full min-w-[1180px] border-separate border-spacing-0 text-sm">
          <caption className="sr-only">
            Consumers, their owners and Key limits, their Keys and the APIs they
            have access to
          </caption>
          <thead>
            <tr>
              <th scope="col" className={`${head} w-[18%]`}>
                Consumer
              </th>
              <th scope="col" className={`${head} w-[16%]`}>
                Owner
              </th>
              <th scope="col" className={`${head} w-[12%]`}>
                Key limit
              </th>
              <th scope="col" className={`${head} w-[24%]`}>
                Keys
              </th>
              <th scope="col" className={`${head} w-[18%]`}>
                APIs with access
              </th>
              <th scope="col" className={`${head} w-[12%]`}>
                Actions
              </th>
            </tr>
          </thead>
          <tbody>
            {consumers.map((consumer) => (
              <tr key={consumer.name} className="hover:bg-accent/40">
                <th scope="row" className={`${cell} text-left font-normal`}>
                  <div className="flex items-start gap-3">
                    <Avatar name={consumer.name} />
                    <div className="flex min-w-0 flex-col gap-1">
                      <Link
                        to={`/consumers/${consumer.name}`}
                        className={`${link} font-semibold break-all`}
                      >
                        {consumer.name}
                      </Link>
                      <ConsumerStateLabel
                        state={stateOf(consumer)}
                        outdated={outdated}
                      />
                    </div>
                  </div>
                </th>
                <td className={cell}>
                  <OwnerText consumer={consumer} />
                </td>
                <td className={cell}>
                  <KeyLimitText consumer={consumer} />
                </td>
                <td className={cell}>
                  <KeysCell
                    consumer={consumer}
                    revoking={(keyId) =>
                      revoke.isPending &&
                      revoke.variables.consumerName === consumer.name &&
                      revoke.variables.keyId === keyId
                    }
                    onRevoke={(keyId) =>
                      revoke.mutate({ consumerName: consumer.name, keyId })
                    }
                  />
                </td>
                <td className={cell}>
                  <ApisCell consumer={consumer} />
                </td>
                <td className={cell}>
                  <div className="flex flex-col items-start gap-2">
                    <IssueKey
                      consumerName={consumer.name}
                      apiNames={consumer.apis.map(({ apiName }) => apiName)}
                      disabled={consumer.deleting}
                      variant="outline"
                      label={`Create Key for ${consumer.name}`}
                    >
                      Create Key
                    </IssueKey>
                    <EditConsumer consumer={consumer} />
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {revoke.isError && (
        <Notice tone="error" role="alert" title="The key was not revoked">
          <p>{accessFailure(revoke.error)}</p>
        </Notice>
      )}
      <SideNotes />
    </>
  );
}
