// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { StatusMark, type StatusKind } from "@/components/status-mark";
import type { ConsumerState } from "@/consumers/state";

const looks: Record<ConsumerState, { label: string; kind: StatusKind }> = {
  active: { label: "Active", kind: "ready" },
  waiting: { label: "Waiting", kind: "waiting" },
  error: { label: "Error", kind: "error" },
  deleting: { label: "Deleting", kind: "waiting" },
  unused: { label: "No key or API", kind: "draft" },
};

/**
 * The state of a Consumer, in words and with a dot. From an outdated answer a
 * success is not repeated, only remembered.
 */
export function ConsumerStateLabel({
  state,
  outdated,
}: {
  state: ConsumerState;
  outdated: boolean;
}) {
  const doubtful = outdated && state === "active";
  const { label, kind } = looks[doubtful ? "unused" : state];
  return (
    <>
      <StatusMark kind={kind}>{doubtful ? "Unknown" : label}</StatusMark>
      {doubtful && (
        <span className="block text-xs text-muted-foreground">
          Last read: {looks.active.label}
        </span>
      )}
    </>
  );
}
