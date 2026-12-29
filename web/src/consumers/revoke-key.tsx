// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import { lastUse } from "@/consumers/last-use";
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
  // An expired one works nowhere: only its row goes.
  const expired = item.status === "expired";
  const used = lastUse(item);
  const [verb, doing] = expired
    ? ["Remove", "Removing"]
    : ["Revoke", "Revoking"];
  return (
    <Confirm
      action={action}
      // The name starts with the text on the button (WCAG 2.5.3).
      label={`${revoking ? doing : verb} key ${item.prefix} of ${consumerName}`}
      title={`${verb} key ${item.prefix}…?`}
      description={
        expired ? (
          <>
            The key {item.prefix}…{item.note ? ` (${item.note})` : ""} of{" "}
            {consumerName} has expired: no API accepts it. It leaves the list.
          </>
        ) : (
          <>
            The key {item.prefix}…{item.note ? ` (${item.note})` : ""} of{" "}
            {consumerName} stops being accepted by every API, for good. A
            revoked key cannot be used again: whoever uses it needs a new one.
            The revocation shows as pending until the Gateway refuses the key,
            about 12 seconds.{used && ` ${used}.`}
          </>
        )
      }
      confirm={`${verb} key`}
      disabled={revoking}
      onConfirm={onRevoke}
    >
      {revoking ? `${doing}…` : verb}
    </Confirm>
  );
}
