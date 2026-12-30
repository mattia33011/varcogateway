// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";

import type { Schemas } from "@/api/client";

const written = (n: number) => n.toLocaleString("en-US");

/** Why a Gateway is not counted, and what to set. */
function HowToCount() {
  return (
    <a
      href="https://github.com/mattia33011/varcogateway/blob/main/docs/limits.md#counting-the-replicas-of-the-proxy"
      target="_blank"
      rel="noreferrer"
      className="underline underline-offset-2"
    >
      Why
      <span className="sr-only"> (opens in a new tab)</span>
    </a>
  );
}

/** The limit of a deployed API, in one line under the number. */
export function LimitNote({
  limit: { requests, unit },
  replicas,
}: {
  limit: Schemas["RateLimit"];
  replicas: number | undefined;
}) {
  if (!replicas) {
    return (
      <>
        On each proxy replica: with several, more get through in total. Varco
        cannot tell how many this Gateway has. <HowToCount />
      </>
    );
  }
  return replicas === 1
    ? "On each proxy replica. There is 1 now, so this is also the total."
    : `On each proxy replica. There are ${replicas} now: up to ${written(replicas * requests)} per ${unit} in total.`;
}

/**
 * What is said of a limit that is counted for all the replicas together. While
 * nobody can count, what is left is the limit of each replica.
 */
export function SharedNote({
  counting,
  children,
}: {
  counting: boolean | undefined;
  children: ReactNode;
}) {
  return counting === false ? (
    <>
      The total is not guaranteed now: the store that counts the requests does
      not answer. {children}
    </>
  ) : (
    "In total, for all the proxy replicas together."
  );
}

/**
 * What a limit comes to when each replica of the proxy counts on its own: the
 * sum, and what to write to get a total. Nothing is enforced on the sum.
 */
export function LimitInTotal({
  requests,
  unit,
  replicas,
}: {
  /** As typed. */
  requests: string;
  unit: Schemas["RateLimitUnit"];
  replicas: number | undefined;
}) {
  const limit = /^[1-9]\d*$/.test(requests.trim()) ? Number(requests) : 0;
  // An example, when the number of replicas is not known.
  const count = replicas ?? 3;
  return (
    <div className="grid gap-1 rounded-md bg-muted p-3 text-[13px] text-text-2 sm:col-span-2">
      {limit > 0 && (
        <p className="font-medium text-text">
          {!replicas && "For example, "}
          {count} {count === 1 ? "replica" : "replicas"} × {written(limit)} = up
          to {written(count * limit)} requests per {unit} in total
        </p>
      )}
      <p>
        Each proxy replica counts on its own.{" "}
        {!replicas ? (
          <>
            Varco cannot tell how many replicas this Gateway has. <HowToCount />{" "}
            For a total of your choice, divide it by their number and write the
            result above.
          </>
        ) : replicas === 1 ? (
          "This Gateway has 1 now, so the limit is also the total. With more replicas the total grows."
        ) : (
          `This Gateway has ${replicas} now. For a total of your choice, divide it by ${replicas} and write the result above. If the number of replicas changes, so does the total.`
        )}
      </p>
    </div>
  );
}
