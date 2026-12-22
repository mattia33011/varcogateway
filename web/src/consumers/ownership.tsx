// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { countedKeys } from "@/consumers/counted-keys";

/** The owner, as the identity is given, or that there is none. */
export function OwnerText({ consumer }: { consumer: Schemas["Consumer"] }) {
  return consumer.owner ? (
    <span className="font-mono text-[12.5px] break-all">{consumer.owner}</span>
  ) : (
    <span className="text-[13px] text-muted-foreground">No owner</span>
  );
}

/**
 * The Key limit. Only a Consumer with an owner has one. The default of the
 * configuration is not in the contract for Operators, so a Consumer on the
 * default says so and shows its count alone.
 */
export function KeyLimitText({ consumer }: { consumer: Schemas["Consumer"] }) {
  if (!consumer.owner) {
    return (
      <span className="text-[13px] text-muted-foreground">
        No limit: it has no owner
      </span>
    );
  }
  const count = countedKeys(consumer);
  const { maxKeys } = consumer;
  if (maxKeys === undefined) {
    return (
      <div className="flex flex-col gap-0.5 text-[13px]">
        <span>
          {count} {count === 1 ? "Key" : "Keys"}
        </span>
        <span className="text-muted-foreground">Default limit</span>
      </div>
    );
  }
  const full = count >= maxKeys;
  return (
    <div className="flex flex-col gap-0.5 text-[13px]">
      <span className={full ? "font-medium text-warning" : undefined}>
        {count} of {maxKeys} Keys
      </span>
      {full ? (
        <span className="text-warning">Limit reached</span>
      ) : (
        <span className="text-muted-foreground">Set for this Consumer</span>
      )}
    </div>
  );
}
