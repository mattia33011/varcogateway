// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { KeyRow } from "@/apis/access";
import { createKeyReason } from "@/applications/key-reason";

/**
 * The Keys of an application, each revoked on its own after asking: the same
 * rows as on the Consumer screens. A Key never shows its value, only its
 * prefix; a Key being revoked still shows, and does not count for the limit.
 */
export function KeysList({
  application,
  revoking,
  onRevoke,
}: {
  application: Schemas["Application"];
  /** The id of a Key whose revocation is on its way. */
  revoking: string | undefined;
  onRevoke: (keyId: string) => void;
}) {
  const { name, keys } = application;
  if (keys.length === 0) {
    return (
      <p className="border-t py-3 text-sm text-text-3">
        No Key yet. Create the first one to call the APIs of this application.
      </p>
    );
  }
  return (
    <>
      <ul aria-label={`Keys of ${name}`}>
        {keys.map((item) => (
          <KeyRow
            key={item.id}
            consumerName={name}
            item={item}
            action="owner"
            held={createKeyReason(application)}
            revoking={revoking === item.id}
            onRevoke={() => onRevoke(item.id)}
          />
        ))}
      </ul>
      <p className="border-t pt-4 text-sm text-pretty text-text-2">
        Replace makes a new Key while the old one still works: move your
        application to it, then revoke the old one. A Key being revoked, or
        expired, does not count for the limit.
        {keys.some(({ status }) => status === "error") &&
          " A Key in Error is not accepted yet by one of the APIs: if it does not recover, ask an Operator."}
      </p>
    </>
  );
}
