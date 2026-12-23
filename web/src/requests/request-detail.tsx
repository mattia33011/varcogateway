// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { MouseEvent, ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { apisQuery } from "@/api/queries";
import { remedies } from "@/apis/remedies";
import { Notice } from "@/components/box";
import { End, Gate, Stage, Wire, type WireKind } from "@/components/gate";
import { Page } from "@/components/page";
import { StatusMark } from "@/components/status-mark";
import { Button } from "@/components/ui/button";
import { ageOf, lookOf } from "@/requests/list";
import type { Verb } from "@/requests/use-requests";
import { ActionButton } from "@/session/action-button";

type Item = Schemas["AccessRequest"];

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

function Day({ time }: { time: string }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time}>{day.format(date)}</time>
  );
}

function Asked({ item, now }: { item: Item; now: number }) {
  const date = new Date(item.createdAt);
  const age = ageOf(item.createdAt, now);
  return (
    <>
      {item.requester} asked{" "}
      {Number.isNaN(date.getTime()) ? (
        age
      ) : (
        <time dateTime={item.createdAt} title={date.toLocaleString("en")}>
          {age}
          {age !== "just now" && " ago"}
        </time>
      )}
      .
    </>
  );
}

const words = {
  approved: "Approved",
  rejected: "Rejected",
  withdrawn: "Withdrawn",
} as const;

/** How the request ended, who decided and when. */
function Outcome({ item }: { item: Item }) {
  if (item.state === "pending") {
    return null;
  }
  return (
    <>
      {" "}
      {words[item.state]}
      {item.decidedBy && ` by ${item.decidedBy}`}
      {item.decidedAt && (
        <>
          {" "}
          on <Day time={item.decidedAt} />
        </>
      )}
      .{item.applicationRemoved && " The application was deleted since."}
    </>
  );
}

const wires: Record<Item["state"], WireKind> = {
  pending: "off",
  approved: "open",
  rejected: "stopped",
  withdrawn: "off",
};

function RequestPath({
  item,
  applying,
  now,
  api,
}: {
  item: Item;
  applying: Verb | undefined;
  now: number;
  api: Schemas["ApiSummary"] | undefined;
}) {
  const wire = item.statusReason ? "stopped" : wires[item.state];
  return (
    <Stage>
      <div className="stage-path">
        <End label="Application" value={item.application}>
          <span className="text-sm wrap-anywhere text-text-3">
            Asked by {item.requester}
          </span>
        </End>
        <Wire kind={wire} />
        <Gate
          kind={lookOf(item, applying, now).gate}
          className="size-24 md:size-[132px]"
        />
        <Wire kind={wire} />
        <End label="API" value={item.apiName}>
          {api && (
            <Link
              to={`/apis/${api.name}`}
              className="inline-flex min-h-8 items-center text-sm font-medium text-primary underline underline-offset-4"
            >
              {api.accessCount === 1
                ? "1 Consumer has access"
                : `${api.accessCount} Consumers have access`}
            </Link>
          )}
        </End>
      </div>
    </Stage>
  );
}

const Section = ({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) => (
  <section className="flex max-w-[70ch] flex-col gap-2.5 wrap-anywhere">
    <h2 className="text-xl font-semibold tracking-[-0.015em]">{title}</h2>
    {children}
  </section>
);

/** The question, and the two answers. */
function Decide({
  item,
  applying,
  onDecide,
}: {
  item: Item;
  applying: Verb | undefined;
  onDecide: (verb: Verb, event: MouseEvent<HTMLElement>) => void;
}) {
  // Focusable and explained, not removed, so the focus does not fall to the page.
  const reason = applying
    ? "The decision is taken: the controller is applying it."
    : undefined;
  const button = {
    action: "requests.decide",
    disabled: applying !== undefined,
    reason,
    className: "h-[52px] px-7 text-base max-sm:flex-1",
  } as const;
  return (
    <div className="flex flex-col gap-4">
      {applying ? (
        <StatusMark kind="waiting">
          Applying {applying === "approve" ? "approval" : "rejection"}…
        </StatusMark>
      ) : (
        <p className="max-w-[60ch] text-base text-pretty text-text-2">
          If you approve, the application gets its Access and {item.requester}{" "}
          creates the Key. If you reject, you can say why.
        </p>
      )}
      <div className="flex flex-wrap gap-2.5">
        <ActionButton
          {...button}
          aria-label={`Approve ${item.application} on ${item.apiName}`}
          onClick={(event) => onDecide("approve", event)}
        >
          Approve
        </ActionButton>
        <ActionButton
          {...button}
          variant="outline"
          aria-label={`Reject ${item.application} on ${item.apiName}`}
          onClick={(event) => onDecide("reject", event)}
        >
          Reject
        </ActionButton>
      </div>
    </div>
  );
}

/** One request at a time, as the question it is. */
export function RequestDetail({
  item,
  now,
  applying,
  embedded,
  above,
  next,
  onDecide,
}: {
  item: Item;
  /** When the list was read: the moment the ages are told at. */
  now: number;
  applying: Verb | undefined;
  /** Next to the list, which holds the title of the page. */
  embedded: boolean;
  above: ReactNode;
  /** The next request to decide, once this one is answered. */
  next: Item | undefined;
  onDecide: (item: Item, verb: Verb, event: MouseEvent<HTMLElement>) => void;
}) {
  const { data: apis } = useQuery(apisQuery);
  const api = apis?.find(({ name }) => name === item.apiName);
  const pending = item.state === "pending";
  const previous = item.previousOutcome;
  return (
    <Page
      embedded={embedded}
      above={above}
      title={
        pending
          ? `Let ${item.application} call ${item.apiName}?`
          : `${item.application} asked to call ${item.apiName}`
      }
      description={
        <>
          <Asked item={item} now={now} />
          <Outcome item={item} />
        </>
      }
    >
      <RequestPath item={item} applying={applying} now={now} api={api} />
      {item.statusReason && (
        <Notice
          tone="warning"
          title={
            pending ? "The decision could not be applied" : "Why it was closed"
          }
        >
          <p>{item.statusReason.message}</p>
          <p className="text-text-2">{remedies[item.statusReason.code]}</p>
        </Notice>
      )}
      <Section title="Their reason">
        {item.reason ? (
          <p className="text-lg text-pretty">“{item.reason}”</p>
        ) : (
          <p className="text-text-3">No reason given</p>
        )}
        {previous && (
          <p className="text-text-2">
            <span className="font-medium text-foreground">Asked before:</span>{" "}
            {words[previous.state as keyof typeof words].toLowerCase()} on{" "}
            <Day time={previous.decidedAt} />
            {previous.decisionReason && <>, “{previous.decisionReason}”</>}
          </p>
        )}
        {pending && api?.rateLimit && (
          <p className="text-text-3">
            {api.name} allows {api.rateLimit.requests} requests per{" "}
            {api.rateLimit.unit}, shared by everyone who calls it.
          </p>
        )}
      </Section>
      {item.decisionReason && (
        <Section title="The answer">
          <p className="text-lg text-pretty">“{item.decisionReason}”</p>
        </Section>
      )}
      {pending && (
        <Decide
          item={item}
          applying={applying}
          onDecide={(verb, event) => onDecide(item, verb, event)}
        />
      )}
      {next && (applying || !pending) && (
        <div>
          <Button asChild variant="outline">
            <Link to={`/requests/${next.id}`}>
              Next: {next.application} for {next.apiName}
            </Link>
          </Button>
        </div>
      )}
    </Page>
  );
}
