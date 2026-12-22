// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ChevronDownIcon, ChevronRightIcon } from "lucide-react";
import { Fragment, useId, useState } from "react";

import type { Schemas } from "@/api/client";
import { IssueKey } from "@/apis/issue-key";
import { createKeyReason } from "@/applications/key-reason";
import { KeysList } from "@/applications/keys-list";
import { focusRing } from "@/components/ui/focus";

type Application = Schemas["Application"];

const head =
  "border-b px-4 py-3 text-left text-xs font-medium tracking-wider text-muted-foreground uppercase";
const cell =
  "border-b border-hairline px-4 py-3.5 align-top [tbody>tr:last-child_&]:border-b-0";

function Meter({ application }: { application: Application }) {
  const { keyCount, keyLimit, keys } = application;
  const going = keys.filter(({ status }) => status === "revoking").length;
  const full = keyCount >= keyLimit;
  return (
    <div className="flex flex-col gap-0.5 text-[13px]">
      <span className={full ? "font-medium text-warning" : undefined}>
        {keyCount} of {keyLimit} Keys
      </span>
      {full && <span className="text-warning">Limit reached</span>}
      {going > 0 && (
        <span className="text-muted-foreground">{going} being revoked</span>
      )}
    </div>
  );
}

function Row({
  application,
  pendingApis,
  open,
  onToggle,
  revoking,
  onRevoke,
}: {
  application: Application;
  /** The APIs this application has asked for and waits for. */
  pendingApis: string[];
  open: boolean;
  onToggle: () => void;
  revoking: string | undefined;
  onRevoke: (keyId: string) => void;
}) {
  const panel = useId();
  const { name, accesses, keys } = application;
  const reason = createKeyReason(application);
  const first = keys.length === 0 && accesses.length > 0;
  return (
    <Fragment>
      <tr className="hover:bg-accent/40">
        <th scope="row" className={`${cell} text-left font-normal`}>
          <div className="flex flex-col items-start gap-2">
            <button
              type="button"
              aria-expanded={open}
              aria-controls={panel}
              onClick={onToggle}
              className={`-ml-1 flex min-h-6 items-center gap-1.5 rounded-sm px-1 font-mono font-semibold break-all ${focusRing}`}
            >
              {open ? (
                <ChevronDownIcon className="size-4 shrink-0" aria-hidden />
              ) : (
                <ChevronRightIcon className="size-4 shrink-0" aria-hidden />
              )}
              {name}
            </button>
            {/* In the first cell, so that it stays in view on a narrow screen. */}
            <IssueKey
              owner
              consumerName={name}
              variant={first ? "default" : "outline"}
              disabled={reason !== undefined}
              {...(reason && { reason })}
              // The name starts with the visible words (WCAG 2.5.3).
              label={
                first
                  ? `Create your first Key for ${name}`
                  : `Create Key for ${name}`
              }
            >
              {first ? "Create your first Key" : "Create Key"}
            </IssueKey>
          </div>
        </th>
        <td className={cell}>
          {accesses.length === 0 && pendingApis.length === 0 ? (
            <span className="text-[13px] text-muted-foreground">
              No API yet
            </span>
          ) : (
            <ul
              aria-label={`APIs of ${name}`}
              className="flex flex-wrap gap-1.5"
            >
              {accesses.map(({ apiName }) => (
                <li key={apiName}>
                  <code className="rounded-sm bg-badge-protected px-2 py-0.5 text-xs text-badge-protected-foreground">
                    {apiName}
                  </code>
                </li>
              ))}
              {pendingApis.map((apiName) => (
                <li key={`pending-${apiName}`}>
                  <code className="rounded-sm border border-dashed px-2 py-0.5 text-xs text-muted-foreground">
                    {apiName} · requested
                  </code>
                </li>
              ))}
            </ul>
          )}
        </td>
        <td className={cell}>
          <Meter application={application} />
        </td>
      </tr>
      {open && (
        <tr>
          <td
            id={panel}
            colSpan={3}
            className="border-b border-hairline bg-background p-0"
          >
            <KeysList
              application={application}
              revoking={revoking}
              onRevoke={onRevoke}
            />
          </td>
        </tr>
      )}
    </Fragment>
  );
}

/** One row per application; a row opens on its Keys. */
export function ApplicationsTable({
  applications,
  pendingApis,
  revoking,
  onRevoke,
}: {
  applications: Application[];
  /** The APIs waiting for a decision, by application name. */
  pendingApis: (application: string) => string[];
  revoking: { application: string; keyId: string } | undefined;
  onRevoke: (application: string, keyId: string) => void;
}) {
  // Rows with something to do start open: no Key yet, or Keys to look at.
  const [open, setOpen] = useState<string[]>(() =>
    applications.length === 1 ? [applications[0]!.name] : [],
  );
  const toggle = (name: string) =>
    setOpen((now) =>
      now.includes(name) ? now.filter((item) => item !== name) : [...now, name],
    );
  return (
    <div
      role="region"
      aria-label="Applications table"
      tabIndex={0}
      className={`overflow-x-auto rounded-xl border bg-card ${focusRing}`}
    >
      <table className="w-full min-w-[640px] border-separate border-spacing-0 text-sm">
        <caption className="sr-only">
          Your applications, the APIs they can call and their Keys
        </caption>
        <thead>
          <tr>
            <th scope="col" className={`${head} w-[34%]`}>
              Application
            </th>
            <th scope="col" className={`${head} w-[40%]`}>
              Access to
            </th>
            <th scope="col" className={`${head} w-[26%]`}>
              Keys
            </th>
          </tr>
        </thead>
        <tbody>
          {applications.map((application) => (
            <Row
              key={application.name}
              application={application}
              pendingApis={pendingApis(application.name)}
              open={open.includes(application.name)}
              onToggle={() => toggle(application.name)}
              revoking={
                revoking?.application === application.name
                  ? revoking.keyId
                  : undefined
              }
              onRevoke={(keyId) => onRevoke(application.name, keyId)}
            />
          ))}
        </tbody>
      </table>
    </div>
  );
}
