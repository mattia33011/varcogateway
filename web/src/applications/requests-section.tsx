// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import { Box } from "@/components/box";
import { StatusMark } from "@/components/status-mark";
import { Button } from "@/components/ui/button";

type Request = Schemas["AccessRequest"];

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

function When({ time }: { time: string }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time}>{day.format(date)}</time>
  );
}

/** The pending and rejected requests of an application, with what to do. */
export function RequestsSection({
  application,
  requests,
  withdrawing,
  onWithdraw,
}: {
  application: string;
  requests: Request[];
  /** Ids of the requests that were withdrawn and are not applied yet. */
  withdrawing: ReadonlySet<string>;
  onWithdraw: (requestId: string) => void;
}) {
  return (
    <Box title="Requests for this application">
      {requests.length === 0 ? (
        <p className="border-t py-3 text-sm text-text-3">
          No request is waiting for a decision or was rejected.
        </p>
      ) : (
        <ul aria-label={`Requests of ${application}`}>
          {requests.map((request) => {
            const going = withdrawing.has(request.id);
            const rejected = request.state === "rejected";
            return (
              <li
                key={request.id}
                className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-t py-3.5"
              >
                <div className="flex min-w-0 flex-[1_1_260px] flex-col gap-1">
                  <strong className="font-semibold wrap-anywhere">
                    {request.apiName}
                  </strong>
                  <span className="max-w-[70ch] text-sm wrap-anywhere text-text-2">
                    {rejected ? (
                      request.decisionReason ? (
                        `“${request.decisionReason}”`
                      ) : (
                        "No reason was given."
                      )
                    ) : (
                      <>
                        Asked on <When time={request.createdAt} />
                      </>
                    )}
                  </span>
                </div>
                <div className="flex flex-wrap items-center gap-4">
                  {rejected ? (
                    <StatusMark kind="error">
                      Rejected
                      {request.decidedAt && (
                        <>
                          {" on "}
                          <When time={request.decidedAt} />
                        </>
                      )}
                    </StatusMark>
                  ) : (
                    <StatusMark kind="waiting">Pending</StatusMark>
                  )}
                  {rejected ? (
                    <Button asChild variant="outline" size="sm">
                      <Link
                        to={`/apis/${request.apiName}`}
                        aria-label={`Ask again for ${request.apiName}`}
                      >
                        Ask again
                      </Link>
                    </Button>
                  ) : (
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
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </Box>
  );
}
