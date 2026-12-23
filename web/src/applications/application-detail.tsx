// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { Link } from "react-router";

import type { Schemas } from "@/api/client";
import { IssueKey } from "@/apis/issue-key";
import { createKeyReason } from "@/applications/key-reason";
import { KeysList } from "@/applications/keys-list";
import { lookOf, meterOf, sentenceOf } from "@/applications/look";
import { RequestsSection } from "@/applications/requests-section";
import { Box } from "@/components/box";
import {
  End,
  Gate,
  Stage,
  Wire,
  type GateKind,
  type WireKind,
} from "@/components/gate";
import { Page } from "@/components/page";

type Application = Schemas["Application"];
type Request = Schemas["AccessRequest"];

const wires: Record<GateKind, WireKind> = {
  ready: "open",
  public: "open",
  waiting: "waiting",
  error: "stopped",
  draft: "off",
};

/** The button of the page: the first Key is the one thing left to do. */
function CreateKey({ application }: { application: Application }) {
  const { name, accesses, keys } = application;
  const reason = createKeyReason(application);
  const first = keys.length === 0 && accesses.length > 0;
  return (
    <IssueKey
      owner
      consumerName={name}
      size="default"
      disabled={reason !== undefined}
      {...(reason && { reason })}
      // The name starts with the visible words (WCAG 2.5.3).
      label={
        first ? `Create your first Key for ${name}` : `Create Key for ${name}`
      }
    >
      {first ? "Create your first Key" : "Create Key"}
    </IssueKey>
  );
}

function ApplicationPath({
  name,
  application,
  waiting,
}: {
  name: string;
  application: Application | undefined;
  /** The APIs asked for, without an answer yet. */
  waiting: string[];
}) {
  const { gate, word } = application
    ? lookOf(application)
    : waiting.length > 0
      ? { gate: "waiting" as const, word: "Waiting for an answer" }
      : { gate: "error" as const, word: "Rejected" };
  const accesses = application?.accesses ?? [];
  const wire = application ? wires[gate] : "off";
  return (
    <Stage>
      <div className="stage-path">
        <End label="Your application" value={name}>
          {application && application.keys.length > 0 && (
            <span className="text-sm text-text-3">{meterOf(application)}</span>
          )}
        </End>
        <Wire kind={wire} />
        <span className="flex flex-col items-center gap-2">
          <Gate kind={gate} className="size-24 md:size-[132px]" />
          <span className="text-sm font-medium text-text-2">{word}</span>
        </span>
        <Wire kind={wire} />
        <End label={accesses.length > 0 ? "Has access to" : "APIs"}>
          {accesses.length + waiting.length === 0 ? (
            <span>None yet</span>
          ) : (
            <ul
              aria-label={`APIs of ${name}`}
              className="flex flex-col gap-1.5 max-sm:items-center"
            >
              {accesses.map(({ apiName }) => (
                <li key={apiName}>
                  <Link
                    to={`/apis/${apiName}`}
                    className="inline-block min-h-6 font-mono text-base font-medium wrap-anywhere underline decoration-border underline-offset-4 hover:decoration-current md:text-[17px]"
                  >
                    {apiName}
                  </Link>
                </li>
              ))}
              {waiting.map((apiName) => (
                <li
                  key={`waiting-${apiName}`}
                  className="text-sm wrap-anywhere text-text-3"
                >
                  {apiName}, requested
                </li>
              ))}
            </ul>
          )}
        </End>
      </div>
    </Stage>
  );
}

/** One application of the person: what it can call, its Keys, its requests. */
export function ApplicationDetail({
  name,
  application,
  requests,
  withdrawing,
  onWithdraw,
  revoking,
  onRevoke,
  above,
  children,
}: {
  name: string;
  /** Absent until a request for it is approved. */
  application: Application | undefined;
  requests: Request[];
  withdrawing: ReadonlySet<string>;
  onWithdraw: (requestId: string) => void;
  /** The id of a Key whose revocation is on its way. */
  revoking: string | undefined;
  onRevoke: (keyId: string) => void;
  above: ReactNode;
  /** What went wrong, over the content. */
  children?: ReactNode;
}) {
  const waiting = requests
    .filter(
      ({ id, state, apiName }) =>
        state === "pending" &&
        !withdrawing.has(id) &&
        !application?.accesses.some((access) => access.apiName === apiName),
    )
    .map(({ apiName }) => apiName);
  const full =
    application !== undefined && application.keyCount >= application.keyLimit;
  return (
    <Page
      title={name}
      above={above}
      description={
        application
          ? sentenceOf(application, requests)
          : waiting.length > 0
            ? "It is waiting for an answer. Once a request is approved, you create its Key here."
            : "No request for it was approved."
      }
      actions={application && <CreateKey application={application} />}
    >
      {children}
      <ApplicationPath
        name={name}
        application={application}
        waiting={waiting}
      />
      {application && (
        <Box
          title="Keys"
          description={
            full
              ? `Limit reached: ${meterOf(application)}. Revoke one to create another.`
              : application.keys.length === 0
                ? "A Key is shown once. Keep it where the application can read it, not in the code."
                : undefined
          }
        >
          <KeysList
            application={application}
            revoking={revoking}
            onRevoke={onRevoke}
          />
        </Box>
      )}
      <RequestsSection
        application={name}
        requests={requests}
        withdrawing={withdrawing}
        onWithdraw={onWithdraw}
      />
    </Page>
  );
}
