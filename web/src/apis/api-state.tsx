// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { cn } from "cn";

import type { ApiState } from "@/apis/list";
import { StatusMark, type StatusKind } from "@/components/status-mark";

const looks: Record<
  ApiState,
  { label: string; kind: StatusKind; pill: string }
> = {
  ready: { label: "Ready", kind: "ready", pill: "bg-primary-soft" },
  waiting: { label: "Waiting", kind: "waiting", pill: "bg-warning-soft" },
  error: { label: "Error", kind: "error", pill: "bg-danger-soft" },
  withdrawing: {
    label: "Withdrawing",
    kind: "waiting",
    pill: "bg-warning-soft",
  },
  deleting: { label: "Deleting", kind: "waiting", pill: "bg-warning-soft" },
  draft: { label: "Draft", kind: "draft", pill: "bg-secondary" },
  unknown: { label: "Unknown", kind: "draft", pill: "bg-secondary" },
};

/**
 * The state of an API, in words and with a dot. From an outdated answer a
 * success is not repeated, only remembered.
 */
export function ApiStateLabel({
  state,
  outdated,
  pill = false,
}: {
  state: ApiState;
  outdated: boolean;
  /** In a pill, as in the header of the API. */
  pill?: boolean;
}) {
  const doubtful = outdated && state === "ready";
  const { label, kind, pill: tint } = looks[doubtful ? "unknown" : state];
  return (
    <>
      <span
        className={cn(pill && ["inline-flex rounded-full px-3 py-1", tint])}
      >
        <StatusMark kind={kind}>{label}</StatusMark>
      </span>
      {doubtful && (
        <span className="block text-xs text-muted-foreground">
          Last read: {looks.ready.label}
        </span>
      )}
    </>
  );
}
