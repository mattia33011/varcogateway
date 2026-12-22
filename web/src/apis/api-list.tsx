// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { MouseEvent } from "react";
import { cn } from "cn";
import { Link, useNavigate } from "react-router";

import type { Schemas } from "@/api/client";
import { ApiStateLabel } from "@/apis/api-state";
import {
  formatAddress,
  formatBackend,
  formatRateLimit,
  stateOf,
} from "@/apis/list";
import { Tag } from "@/components/tag";

type Api = Schemas["ApiSummary"];

const cell = "px-4 py-3.5 align-middle";

/** Protected and Public as the pills of the design. */
function AccessBadge({ api }: { api: Api }) {
  const isPublic = api.protection === "public";
  return (
    <>
      <span
        className={cn(
          "inline-block rounded-full px-2.5 py-1 text-xs font-semibold",
          isPublic
            ? "bg-badge-public text-text-3"
            : "bg-badge-protected text-badge-protected-foreground",
        )}
      >
        {isPublic ? "Public" : "Protected"}
      </span>
      {!isPublic && (
        <span className="mt-1 block text-xs text-muted-foreground tabular-nums">
          {api.accessCount === 1 ? "1 Access" : `${api.accessCount} Accesses`}
        </span>
      )}
    </>
  );
}

function Nothing({ children }: { children: string }) {
  return (
    <>
      <span aria-hidden className="text-muted-foreground">
        —
      </span>
      <span className="sr-only">{children}</span>
    </>
  );
}

function Address({ api }: { api: Api }) {
  const address = formatAddress(api.address);
  const previous = formatAddress(api.previousAddress);
  const gateway = api.address?.gateway;
  if (!address) {
    return (
      <span className="text-[13px] text-muted-foreground italic">
        No address yet
      </span>
    );
  }
  return (
    <span className="flex flex-col gap-0.5">
      <code className="text-[13px] break-words text-text-2">{address}</code>
      {previous && (
        <s className="font-mono text-xs break-all text-muted-foreground">
          <span className="sr-only">Previous address, still answering: </span>
          {previous}
        </s>
      )}
      {gateway?.name && (
        <span className="text-xs text-muted-foreground">
          Gateway {gateway.namespace}/{gateway.name}
        </span>
      )}
    </span>
  );
}

function Backend({ api }: { api: Api }) {
  const text = formatBackend(api.backend);
  if (!text) {
    return <Nothing>No backend yet</Nothing>;
  }
  return (
    <span className="flex flex-col gap-0.5">
      <code className="text-[13px] break-words text-muted-foreground">
        {text}
      </code>
      {api.backend?.type === "external" && (
        <span className="text-xs text-muted-foreground">External host</span>
      )}
    </span>
  );
}

function Row({ api, outdated }: { api: Api; outdated: boolean }) {
  const navigate = useNavigate();
  const to = `/apis/${api.name}`;
  const limit = formatRateLimit(api.rateLimit);

  // A convenience for the pointer: the link in the name cell is the way for
  // the keyboard and for assistive technology.
  function open(event: MouseEvent<HTMLTableRowElement>) {
    const target = event.target as HTMLElement;
    if (target.closest("a, button") || window.getSelection()?.toString()) {
      return;
    }
    void navigate(to);
  }

  return (
    <tr
      onClick={open}
      className="cursor-pointer border-t first:border-t-0 hover:bg-accent"
    >
      <th scope="row" className={cn(cell, "text-left font-semibold")}>
        <Link
          to={to}
          className="break-all rounded-sm outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring"
        >
          {api.name}
        </Link>
        <span className="mt-1 flex flex-wrap gap-1 empty:hidden">
          {api.pendingChanges && <Tag tone="pending">Pending changes</Tag>}
          {api.protection === "public" && <Tag tone="caution">Public</Tag>}
        </span>
      </th>
      <td className={cell}>
        <Address api={api} />
      </td>
      <td className={cell}>
        <Backend api={api} />
      </td>
      <td className={cell}>
        <AccessBadge api={api} />
      </td>
      <td className={cn(cell, "whitespace-nowrap text-text-2 tabular-nums")}>
        {limit ?? <Nothing>No limit</Nothing>}
      </td>
      <td className={cn(cell, "min-w-40")}>
        <ApiStateLabel state={stateOf(api)} outdated={outdated} />
        {api.reason && (
          <span className="mt-0.5 block text-[13px] text-muted-foreground">
            {api.reason.message}
          </span>
        )}
        {api.warnings.map((warning, index) => (
          <span key={index} className="mt-0.5 block text-[13px] text-warning">
            {warning.message}
          </span>
        ))}
      </td>
    </tr>
  );
}

const headings = [
  ["API", "w-[18%]"],
  ["Address", "w-[26%]"],
  ["Backend", "w-[19%]"],
  ["Access", "w-[11%]"],
  ["Rate limit", "w-[11%]"],
  ["Status", "w-[15%]"],
] as const;

/**
 * The table of APIs. A wide one scrolls inside its frame, not the page; the
 * frame takes the focus so that the keyboard can scroll it.
 */
export function ApiList({
  apis,
  outdated,
}: {
  apis: Api[];
  outdated: boolean;
}) {
  return (
    <div
      role="region"
      aria-label="APIs table"
      tabIndex={0}
      className="relative overflow-x-auto rounded-xl border bg-card outline-none focus-visible:ring-[3px] focus-visible:ring-ring"
    >
      <table aria-label="APIs" className="w-full min-w-[900px] text-sm">
        <thead>
          <tr className="border-b">
            {headings.map(([title, width]) => (
              <th
                key={title}
                scope="col"
                className={cn(
                  width,
                  "px-4 py-3 text-left whitespace-nowrap text-xs font-medium tracking-wider text-muted-foreground uppercase",
                )}
              >
                {title}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {apis.map((api) => (
            <Row key={api.name} api={api} outdated={outdated} />
          ))}
        </tbody>
      </table>
    </div>
  );
}
