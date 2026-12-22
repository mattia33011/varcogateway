// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { StatusMark, type StatusKind } from "@/components/status-mark";

const day = new Intl.DateTimeFormat("en", { dateStyle: "medium" });

const looks: Record<
  Schemas["CatalogAccessState"],
  { kind: StatusKind; word: string }
> = {
  pending: { kind: "waiting", word: "Pending" },
  granted: { kind: "ready", word: "Granted" },
  rejected: { kind: "error", word: "Rejected" },
};

function When({ time }: { time: string }) {
  const date = new Date(time);
  return Number.isNaN(date.getTime()) ? (
    <>{time}</>
  ) : (
    <time dateTime={time}>{day.format(date)}</time>
  );
}

/** The state of each application of the person for one API. */
export function YourAccess({ api }: { api: Schemas["CatalogApi"] }) {
  if (api.protection === "public") {
    return (
      <span className="text-[13px] text-muted-foreground">Not needed</span>
    );
  }
  if (api.applications.length === 0) {
    return (
      <span className="text-[13px] text-muted-foreground">No request yet</span>
    );
  }
  return (
    <ul
      aria-label={`Your applications on ${api.name}`}
      className="flex flex-col gap-2"
    >
      {api.applications.map((item) => {
        const { kind, word } = looks[item.state];
        return (
          <li key={item.application} className="flex flex-col gap-0.5">
            <span className="font-mono text-xs break-all">
              {item.application}
            </span>
            <StatusMark kind={kind}>
              {word}
              {item.decidedAt && (
                <span className="font-normal text-muted-foreground">
                  {" · "}
                  <When time={item.decidedAt} />
                </span>
              )}
            </StatusMark>
            {item.decisionReason && (
              <span className="max-w-64 text-xs break-words text-muted-foreground">
                “{item.decisionReason}”
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}
