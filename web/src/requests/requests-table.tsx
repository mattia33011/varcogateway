// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { MouseEvent } from "react";

import type { Schemas } from "@/api/client";
import { remedies } from "@/apis/remedies";
import { StatusMark, type StatusKind } from "@/components/status-mark";
import { ageOf } from "@/requests/list";
import type { Verb } from "@/requests/use-requests";
import { ActionButton } from "@/session/action-button";

type Item = Schemas["AccessRequest"];

// Under 1024 px the table is a list of cards: there are seven columns, and the
// buttons of a row must not wait at the end of a horizontal scroll. Each cell
// names itself with its `data-label`.
const head =
  "border-b px-4 py-3 text-left text-xs font-medium tracking-wider text-muted-foreground uppercase";
const cell =
  "max-lg:flex max-lg:flex-col max-lg:gap-0.5 max-lg:before:text-xs max-lg:before:font-medium max-lg:before:tracking-wider max-lg:before:text-muted-foreground max-lg:before:uppercase max-lg:before:content-[attr(data-label)] lg:border-b lg:border-hairline lg:px-4 lg:py-3.5 lg:align-top lg:[tbody>tr:last-child_&]:border-b-0";

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

const looks: Record<Item["state"], { kind: StatusKind; word: string }> = {
  pending: { kind: "waiting", word: "Pending" },
  approved: { kind: "ready", word: "Approved" },
  rejected: { kind: "error", word: "Rejected" },
  withdrawn: { kind: "draft", word: "Withdrawn" },
};

function When({ time, now }: { time: string; now: number }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time} title={date.toLocaleString("en")}>
      {ageOf(time, now)}
    </time>
  );
}

function Day({ time }: { time: string }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time}>{day.format(date)}</time>
  );
}

/** How the last ask of the same person, API and application ended. */
function Previous({
  outcome,
}: {
  outcome: NonNullable<Item["previousOutcome"]>;
}) {
  return (
    <p className="mt-1.5 text-xs break-words text-muted-foreground">
      <span className="font-medium text-foreground">Asked before:</span>{" "}
      {looks[outcome.state].word.toLowerCase()} on{" "}
      <Day time={outcome.decidedAt} />
      {outcome.decisionReason && <> “{outcome.decisionReason}”</>}
    </p>
  );
}

function Status({
  item,
  applying,
}: {
  item: Item;
  applying: Verb | undefined;
}) {
  const { kind, word } = looks[item.state];
  return (
    <div className="flex flex-col gap-0.5">
      <StatusMark kind={applying ? "waiting" : kind}>
        {applying
          ? `Applying ${applying === "approve" ? "approval" : "rejection"}…`
          : item.applicationRemoved
            ? `${word}, application deleted`
            : word}
      </StatusMark>
      {item.decidedAt && (
        <span className="text-xs break-words text-muted-foreground">
          {item.decidedBy && (
            <>
              by <span className="font-mono">{item.decidedBy}</span>,{" "}
            </>
          )}
          <Day time={item.decidedAt} />
        </span>
      )}
      {item.decisionReason && (
        <span className="max-w-64 text-xs break-words text-muted-foreground">
          “{item.decisionReason}”
        </span>
      )}
      {item.statusReason && (
        <div className="mt-1 max-w-64 text-xs break-words">
          <p className="font-medium text-warning">
            {item.statusReason.message}
          </p>
          <p className="text-muted-foreground">
            {remedies[item.statusReason.code]}
          </p>
        </div>
      )}
    </div>
  );
}

function Actions({
  item,
  applying,
  onDecide,
}: {
  item: Item;
  applying: Verb | undefined;
  onDecide: (item: Item, verb: Verb, event: MouseEvent<HTMLElement>) => void;
}) {
  if (item.state !== "pending") {
    return (
      <span className="text-[13px] text-muted-foreground max-lg:hidden">—</span>
    );
  }
  // Focusable and explained, not removed, so the focus does not fall to the page.
  const waiting = applying
    ? "The decision is taken: the controller is applying it."
    : undefined;
  return (
    <div className="flex flex-wrap gap-2 max-lg:[&>button]:flex-1">
      <ActionButton
        action="requests.decide"
        size="sm"
        aria-label={`Approve ${item.application} on ${item.apiName}`}
        disabled={applying !== undefined}
        reason={waiting}
        onClick={(event) => onDecide(item, "approve", event)}
      >
        Approve
      </ActionButton>
      <ActionButton
        action="requests.decide"
        size="sm"
        variant="outline"
        aria-label={`Reject ${item.application} on ${item.apiName}`}
        disabled={applying !== undefined}
        reason={waiting}
        onClick={(event) => onDecide(item, "reject", event)}
      >
        Reject
      </ActionButton>
    </div>
  );
}

export function RequestsTable({
  items,
  applying,
  now,
  onDecide,
}: {
  items: Item[];
  applying: (requestId: string) => Verb | undefined;
  now: number;
  onDecide: (item: Item, verb: Verb, event: MouseEvent<HTMLElement>) => void;
}) {
  return (
    <div className="overflow-hidden rounded-xl border bg-card">
      <table className="block w-full text-sm lg:table lg:border-separate lg:border-spacing-0">
        <caption className="sr-only">
          Requests for access to the APIs you can decide, with their state
        </caption>
        <thead className="max-lg:sr-only">
          <tr>
            <th scope="col" className={`${head} w-[19%]`}>
              Person
            </th>
            <th scope="col" className={`${head} w-[11%]`}>
              API
            </th>
            <th scope="col" className={`${head} w-[12%]`}>
              Application
            </th>
            <th scope="col" className={`${head} w-[20%]`}>
              Reason
            </th>
            <th scope="col" className={`${head} w-[7%]`}>
              Age
            </th>
            <th scope="col" className={`${head} w-[15%]`}>
              State
            </th>
            <th scope="col" className={`${head} w-[16%]`}>
              <span className="sr-only">Decision</span>
            </th>
          </tr>
        </thead>
        <tbody className="max-lg:block">
          {items.map((item) => (
            <tr
              key={item.id}
              className="hover:bg-accent/40 max-lg:flex max-lg:flex-col max-lg:gap-3 max-lg:border-b max-lg:border-hairline max-lg:p-4 max-lg:last:border-b-0"
            >
              <th
                scope="row"
                data-label="Person"
                className={`${cell} text-left font-normal`}
              >
                <span className="font-mono text-xs break-all">
                  {item.requester}
                </span>
              </th>
              <td data-label="API" className={cell}>
                <span className="font-mono break-all">{item.apiName}</span>
              </td>
              <td data-label="Application" className={cell}>
                <span className="font-mono break-all">{item.application}</span>
              </td>
              <td data-label="Reason" className={cell}>
                {item.reason ? (
                  <span className="break-words">{item.reason}</span>
                ) : (
                  <span className="text-[13px] text-muted-foreground">
                    No reason given
                  </span>
                )}
                {item.previousOutcome && (
                  <Previous outcome={item.previousOutcome} />
                )}
              </td>
              <td data-label="Age" className={`${cell} whitespace-nowrap`}>
                <When time={item.createdAt} now={now} />
              </td>
              <td data-label="State" className={cell}>
                <Status item={item} applying={applying(item.id)} />
              </td>
              <td className={cell}>
                <Actions
                  item={item}
                  applying={applying(item.id)}
                  onDecide={onDecide}
                />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
