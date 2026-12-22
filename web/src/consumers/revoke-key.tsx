// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import type { Gate } from "@/session/permissions";

/**
 * The button that revokes a Key, after asking and naming what follows. It is
 * the same in the table, on the page of a Consumer and on the Access tab.
 */
export function RevokeKey({
  consumerName,
  item,
  revoking,
  onRevoke,
  action = "keys.revoke",
}: {
  consumerName: string;
  item: Schemas["Key"];
  /** A revocation is on its way, or the Key is already being revoked. */
  revoking: boolean;
  onRevoke: () => void;
  /** `owner` for the owner of an application, who needs no action. */
  action?: Gate;
}) {
  return (
    <Confirm
      action={action}
      // The name starts with the text on the button (WCAG 2.5.3).
      label={`${revoking ? "Revoking" : "Revoke"} key ${item.prefix} of ${consumerName}`}
      title={`Revoke key ${item.prefix}…?`}
      description={
        <>
          The key {item.prefix}…{item.note ? ` (${item.note})` : ""} of{" "}
          {consumerName} stops being accepted by every API, for good. A revoked
          key cannot be used again: whoever uses it needs a new one. The
          revocation shows as pending until the Gateway refuses the key, about
          12 seconds.
        </>
      }
      confirm="Revoke key"
      disabled={revoking}
      onConfirm={onRevoke}
    >
      {revoking ? "Revoking…" : "Revoke"}
    </Confirm>
  );
}
