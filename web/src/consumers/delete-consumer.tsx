// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { Confirm } from "@/apis/confirm";
import type { useDeleteConsumer } from "@/consumers/use-consumers";

/**
 * Deletes a Consumer, after asking and naming what follows. The panel only
 * asks: the server removes the Keys and the Accesses, and the Consumer stays
 * `deleting` until that is done.
 */
export function DeleteConsumer({
  consumer,
  remove,
}: {
  consumer: Schemas["Consumer"];
  remove: ReturnType<typeof useDeleteConsumer>;
}) {
  const { name } = consumer;
  const keys = consumer.keys.length;
  const apis = consumer.apis.length;
  const busy = consumer.deleting || remove.isPending;
  return (
    <Confirm
      action="consumers.delete"
      label={`Delete the Consumer ${name}`}
      title={`Delete ${name}?`}
      description={
        <>
          The keys of {name} ({keys}) stop working for good, on every API, and
          its Accesses are removed (
          {apis === 0 ? "none" : consumer.apis.map((a) => a.apiName).join(", ")}
          ). Whoever calls with these keys is refused. This cannot be undone: a
          new Consumer with this name starts with no keys and no Accesses.
        </>
      }
      confirm="Delete Consumer"
      disabled={busy}
      quiet
      onConfirm={() => remove.mutate()}
    >
      {busy ? "Deleting…" : "Delete the Consumer"}
    </Confirm>
  );
}
