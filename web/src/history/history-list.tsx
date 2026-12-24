// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { Link } from "react-router";

import { Gate, type GateKind } from "@/components/gate";
import { StatusMark } from "@/components/status-mark";
import {
  notConfirmed,
  relatedPath,
  resourcePath,
  type Entry,
} from "@/history/entry";

const day = new Intl.DateTimeFormat("en", { dateStyle: "full" });
const hour = new Intl.DateTimeFormat("en", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

function Name({
  name,
  to,
}: {
  name: string | undefined;
  to: string | undefined;
}) {
  if (!name) {
    return null;
  }
  return to ? (
    <Link
      to={to}
      className="font-semibold underline decoration-border underline-offset-4 hover:decoration-current"
    >
      {name}
    </Link>
  ) : (
    <strong className="font-semibold">{name}</strong>
  );
}

/** What was done, on what and by whom, as a sentence. */
function sentence(entry: Entry): ReactNode {
  const what = <Name name={entry.resourceName} to={resourcePath(entry)} />;
  const whose = <Name name={entry.relatedName} to={relatedPath(entry)} />;
  const who = <span className="text-text-3">{entry.actor}</span>;
  switch (entry.action) {
    case "session.login":
      return <>{who} signed in</>;
    case "session.logout":
      return <>{who} signed out</>;
    case "api.create":
    case "consumer.create":
      return (
        <>
          {what} was created by {who}
        </>
      );
    case "api.duplicate":
      return (
        <>
          {what} was created from {whose} by {who}
        </>
      );
    case "api.promote":
      return (
        <>
          {whose} was promoted to {what} by {who}
        </>
      );
    case "api.test":
      return (
        <>
          A test request {entry.method && <code>{entry.method}</code>} was sent
          to {what} by {who}
          {entry.status !== undefined && `, answered ${entry.status}`}
        </>
      );
    case "api.startRecording":
      return (
        <>
          {who} started to record the calls of {what}
        </>
      );
    case "api.stopRecording":
      return (
        <>
          {who} stopped recording the calls of {what}
        </>
      );
    case "api.saveDraft":
      return (
        <>
          The draft of {what} was saved by {who}
        </>
      );
    case "api.deploy":
      return (
        <>
          {what} was deployed by {who}
        </>
      );
    case "api.withdraw":
      return (
        <>
          {what} was withdrawn by {who}
        </>
      );
    case "api.discardChanges":
      return (
        <>
          The changes to {what} were discarded by {who}
        </>
      );
    case "api.delete":
    case "consumer.delete":
      return (
        <>
          {what} was deleted by {who}
        </>
      );
    case "access.grant":
      return (
        <>
          {whose} got access to {what} from {who}
        </>
      );
    case "access.remove":
      return (
        <>
          The access of {whose} to {what} was removed by {who}
        </>
      );
    case "consumer.update":
      return (
        <>
          The owner or Key limit of {what} was changed by {who}
        </>
      );
    case "key.create":
      return (
        <>
          A Key of {whose} was created by {who}
        </>
      );
    case "key.revoke":
      return (
        <>
          The Key {what} of {whose} was revoked by {who}
        </>
      );
    case "key.replace":
      return (
        <>
          The Key {what} of {whose} was replaced by {who}
        </>
      );
    case "key.changeExpiry":
      return (
        <>
          The expiry of the Key {what} of {whose} was changed by {who}
        </>
      );
    case "request.create":
      return (
        <>
          Access was asked for by {who} {entry.resourceName && <>({what})</>}
        </>
      );
    case "request.approve":
      return (
        <>
          The request {what} was approved by {who}
        </>
      );
    case "request.reject":
      return (
        <>
          The request {what} was rejected by {who}
        </>
      );
    case "request.withdraw":
      return (
        <>
          The request {what} was withdrawn by {who}
        </>
      );
  }
}

function gateOf(entry: Entry): GateKind {
  if (entry.outcome !== "success") {
    return notConfirmed(entry) ? "waiting" : "error";
  }
  return entry.resourceType === "session" ? "public" : "ready";
}

function Row({ entry }: { entry: Entry }) {
  const date = new Date(entry.time);
  return (
    <li className="flex items-start gap-4 border-t py-4">
      <time
        dateTime={entry.time}
        title={entry.time}
        className="w-11 shrink-0 pt-0.5 text-sm text-text-3 tabular-nums"
      >
        {Number.isNaN(date.getTime()) ? entry.time : hour.format(date)}
      </time>
      <Gate kind={gateOf(entry)} className="size-6" />
      <div className="flex min-w-0 flex-1 flex-wrap items-start justify-between gap-x-6 gap-y-1">
        <p className="min-w-0 flex-[1_1_300px] wrap-anywhere">
          {sentence(entry)}
        </p>
        {entry.outcome === "success" ? (
          <span className="sr-only">Success</span>
        ) : notConfirmed(entry) ? (
          <StatusMark kind="waiting">
            Not confirmed, check the resource
          </StatusMark>
        ) : (
          <StatusMark kind="error">Failed</StatusMark>
        )}
      </div>
    </li>
  );
}

/** The entries, newest first, under the day they happened. */
export function HistoryList({ entries }: { entries: Entry[] }) {
  const days: { title: string; entries: Entry[] }[] = [];
  for (const entry of entries) {
    const date = new Date(entry.time);
    const title = Number.isNaN(date.getTime())
      ? "Unknown day"
      : day.format(date);
    const last = days.at(-1);
    if (last?.title === title) {
      last.entries.push(entry);
    } else {
      days.push({ title, entries: [entry] });
    }
  }
  return days.map(({ title, entries: ofDay }) => (
    <section key={ofDay[0]!.id}>
      <h2 className="pb-3 text-xl font-semibold tracking-[-0.015em]">
        {title}
      </h2>
      <ul aria-label={`History of ${title}`}>
        {ofDay.map((entry) => (
          <Row key={entry.id} entry={entry} />
        ))}
      </ul>
    </section>
  ));
}
