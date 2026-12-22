// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import { StatusMark } from "@/components/status-mark";
import {
  actionLabels,
  notConfirmed,
  relatedPath,
  resourcePath,
  resourceTypeLabels,
  type Entry,
} from "@/history/entry";

const readable = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "medium",
});

function When({ time }: { time: string }) {
  const date = new Date(time);
  return (
    <time dateTime={time} title={time} className="tabular-nums">
      {Number.isNaN(date.getTime()) ? time : readable.format(date)}
    </time>
  );
}

function Name({ name, to }: { name: string; to: string | undefined }) {
  return to ? (
    <Link
      to={to}
      className="rounded-sm font-mono text-[12.5px] underline-offset-2 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring"
    >
      {name}
    </Link>
  ) : (
    <span className="font-mono text-[12.5px]">{name}</span>
  );
}

function Resource({ entry }: { entry: Entry }) {
  return (
    <span className="block min-w-0 break-words">
      <span className="text-muted-foreground">
        {resourceTypeLabels[entry.resourceType]}
      </span>
      {entry.resourceName && (
        <>
          {" "}
          <Name name={entry.resourceName} to={resourcePath(entry)} />
        </>
      )}
      {entry.relatedName && (
        <>
          <span className="text-muted-foreground"> for Consumer </span>
          <Name name={entry.relatedName} to={relatedPath(entry)} />
        </>
      )}
    </span>
  );
}

function Outcome({ entry }: { entry: Entry }) {
  if (entry.outcome === "success") {
    return <StatusMark kind="ready">Success</StatusMark>;
  }
  if (notConfirmed(entry)) {
    return (
      <span className="block">
        <StatusMark kind="waiting">Pending or not confirmed</StatusMark>
        <span className="mt-1 block text-[12.5px] text-muted-foreground">
          Not confirmed: check the resources.
        </span>
      </span>
    );
  }
  return <StatusMark kind="error">Failure</StatusMark>;
}

const cell = "px-4 py-3.5 align-top";

function Row({ entry }: { entry: Entry }) {
  return (
    <tr className="border-t first:border-t-0 hover:bg-accent">
      <td
        className={`${cell} text-[13px] whitespace-nowrap text-muted-foreground`}
      >
        <When time={entry.time} />
      </td>
      <td className={`${cell} text-[13px] break-words`}>{entry.actor}</td>
      <td className={cell}>
        <span className="block">{actionLabels[entry.action]}</span>
        <code className="mt-1 inline-block rounded-md bg-badge-public px-2 py-0.5 text-xs text-text-3">
          {entry.action}
        </code>
      </td>
      <td className={cell}>
        <Resource entry={entry} />
      </td>
      <td className={cell}>
        <Outcome entry={entry} />
      </td>
    </tr>
  );
}

const headings = [
  ["When", "w-[17%]"],
  ["Who", "w-[19%]"],
  ["Action", "w-[18%]"],
  ["Resource", "w-[24%]"],
  ["Outcome", "w-[22%]"],
] as const;

/**
 * The entries as a table. A wide one scrolls inside its frame, not the page;
 * the frame takes the focus so that the keyboard can scroll it.
 */
export function HistoryTable({ entries }: { entries: Entry[] }) {
  return (
    <div
      role="region"
      aria-label="History table"
      tabIndex={0}
      className="relative overflow-x-auto rounded-xl border bg-card outline-none focus-visible:ring-[3px] focus-visible:ring-ring"
    >
      <table aria-label="History" className="w-full min-w-[860px] text-sm">
        <thead>
          <tr className="border-b">
            {headings.map(([title, width]) => (
              <th
                key={title}
                scope="col"
                className={`${width} px-4 py-3 text-left text-xs font-medium tracking-wider whitespace-nowrap text-muted-foreground uppercase`}
              >
                {title}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {entries.map((entry) => (
            <Row key={entry.id} entry={entry} />
          ))}
        </tbody>
      </table>
    </div>
  );
}
