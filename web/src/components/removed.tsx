// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { ListMessage } from "@/components/list-pane";
import { useRemoved } from "@/hooks/removed";

/** Over a list: why the page that was open is no longer there. */
export function Removed({
  what,
  present,
}: {
  /** "API", "Consumer". */
  what: string;
  present: { name: string }[];
}) {
  const name = useRemoved();
  // There may be a new one with the same name since.
  if (name === undefined || present.some((item) => item.name === name)) {
    return null;
  }
  return (
    <ListMessage role="status">
      <p>
        The {what} <strong className="font-semibold">{name}</strong> was
        deleted.
      </p>
    </ListMessage>
  );
}
