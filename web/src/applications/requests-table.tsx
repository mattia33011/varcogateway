// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import { StatusMark } from "@/components/status-mark";
import { focusRing } from "@/components/ui/focus";

type Request = Schemas["AccessRequest"];

const head =
  "border-b px-4 py-3 text-left text-xs font-medium tracking-wider text-muted-foreground uppercase";
const cell =
  "border-b border-hairline px-4 py-3.5 align-top [tbody>tr:last-child_&]:border-b-0";
const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

function When({ time }: { time: string }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time}>{day.format(date)}</time>
  );
}

function State({ request }: { request: Request }) {
  if (request.state === "rejected") {
    return (
      <div className="flex flex-col gap-1">
        <StatusMark kind="error">Rejected</StatusMark>
        {request.decidedAt && (
          <span className="text-xs text-muted-foreground">
            <When time={request.decidedAt} />
          </span>
        )}
        {request.decisionReason ? (
          <span className="max-w-64 text-xs break-words text-muted-foreground">
            Reason: “{request.decisionReason}”
          </span>
        ) : (
          <span className="text-xs text-muted-foreground">
            No reason was given.
          </span>
        )}
      </div>
    );
  }
  return <StatusMark kind="waiting">Pending</StatusMark>;
}

/** The pending and rejected requests of the person, with Withdraw. */
export function RequestsTable({
  requests,
  withdrawing,
  onWithdraw,
}: {
  requests: Request[];
  /** Ids of the requests that were withdrawn and are not applied yet. */
  withdrawing: ReadonlySet<string>;
  onWithdraw: (requestId: string) => void;
}) {
  return (
    <div
      role="region"
      aria-label="Requests table"
      tabIndex={0}
      className={`overflow-x-auto rounded-xl border bg-card ${focusRing}`}
    >
      <table className="w-full min-w-[640px] border-separate border-spacing-0 text-sm">
        <caption className="sr-only">
          Your access requests that wait for a decision or were rejected
        </caption>
        <thead>
          <tr>
            <th scope="col" className={head}>
              API
            </th>
            <th scope="col" className={head}>
              Application
            </th>
            <th scope="col" className={head}>
              State
            </th>
            <th scope="col" className={head}>
              Sent
            </th>
            <th scope="col" className={head}>
              Action
            </th>
          </tr>
        </thead>
        <tbody>
          {requests.map((request) => {
            const going = withdrawing.has(request.id);
            return (
              <tr key={request.id} className="hover:bg-accent/40">
                <th
                  scope="row"
                  className={`${cell} text-left font-mono font-semibold break-all`}
                >
                  {request.apiName}
                </th>
                <td className={`${cell} font-mono break-all`}>
                  {request.application}
                </td>
                <td className={cell}>
                  <State request={request} />
                </td>
                <td className={`${cell} whitespace-nowrap`}>
                  <When time={request.createdAt} />
                </td>
                <td className={cell}>
                  {request.state === "pending" ? (
                    <Confirm
                      action="owner"
                      label={`${going ? "Withdrawing" : "Withdraw"} request of ${request.application} for ${request.apiName}`}
                      title="Withdraw this request?"
                      description={
                        <>
                          The request of {request.application} for{" "}
                          {request.apiName} is taken back and nobody decides it.
                          You can ask again later.
                        </>
                      }
                      confirm="Withdraw request"
                      disabled={going}
                      onConfirm={() => onWithdraw(request.id)}
                    >
                      {going ? "Withdrawing…" : "Withdraw"}
                    </Confirm>
                  ) : (
                    <span className="text-[13px] text-muted-foreground">
                      Ask again in APIs
                    </span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
