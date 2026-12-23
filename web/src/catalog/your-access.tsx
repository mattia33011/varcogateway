// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { Box } from "@/components/box";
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
  if (api.applications.length === 0) {
    return null;
  }
  return (
    <Box title="Your applications">
      <ul aria-label={`Your applications on ${api.name}`}>
        {api.applications.map((item) => {
          const { kind, word } = looks[item.state];
          return (
            <li
              key={item.application}
              className="flex flex-wrap items-start justify-between gap-x-6 gap-y-1 border-t py-3.5"
            >
              <div className="flex min-w-0 flex-[1_1_260px] flex-col gap-1">
                <Link
                  to={`/applications/${item.application}`}
                  className="inline-block min-h-6 self-start font-semibold wrap-anywhere underline decoration-border underline-offset-4 hover:decoration-current"
                >
                  {item.application}
                </Link>
                {item.decisionReason && (
                  <span className="max-w-[70ch] text-sm wrap-anywhere text-text-2">
                    “{item.decisionReason}”
                  </span>
                )}
              </div>
              <StatusMark kind={kind}>
                {word}
                {item.decidedAt && (
                  <>
                    {" on "}
                    <When time={item.decidedAt} />
                  </>
                )}
              </StatusMark>
            </li>
          );
        })}
      </ul>
    </Box>
  );
}
