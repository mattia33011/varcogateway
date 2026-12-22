// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { TriangleAlertIcon } from "lucide-react";
import { Link } from "react-router";

import type { ForeignPolicy } from "@/apis/summary";

function Item({ item }: { item: ForeignPolicy }) {
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2">
      <p className="min-w-0 flex-1 basis-80 text-[13px] break-words text-danger-body">
        <strong className="font-semibold text-destructive">{item.api}</strong>
        {": "}
        {item.policy ? (
          <>
            the policy <code className="text-code-strong">{item.policy}</code>{" "}
            of others prevails over its protection.
          </>
        ) : (
          <>a policy of others prevails over its protection. {item.message}</>
        )}{" "}
        Varco removed its own route and did not change the policy.
      </p>
      <Link
        to={`/apis/${item.api}`}
        aria-label={`View details of ${item.api}`}
        className="rounded-lg border border-danger-border px-3.5 py-2 text-sm font-semibold text-destructive outline-none hover:bg-danger/10 focus-visible:ring-[3px] focus-visible:ring-ring"
      >
        View details
      </Link>
    </li>
  );
}

/**
 * APIs in error because of a policy of others. Every one is listed, with the
 * policy when the status names it: Varco never changes it, so the way out is in
 * the details of the API.
 */
export function ForeignPolicyBanner({ items }: { items: ForeignPolicy[] }) {
  if (items.length === 0) {
    return null;
  }
  const one = items.length === 1;
  return (
    <div
      role="alert"
      className="flex gap-4 rounded-xl border border-danger-border bg-danger-soft px-5 py-4"
    >
      <TriangleAlertIcon
        aria-hidden
        className="mt-0.5 size-[22px] shrink-0 text-danger"
      />
      <div className="flex min-w-0 flex-1 flex-col gap-3">
        <h2 className="text-sm font-semibold text-destructive">
          {one
            ? "A policy of others is in the way of an API"
            : `Policies of others are in the way of ${items.length} APIs`}
        </h2>
        <ul className="flex flex-col gap-3">
          {items.map((item) => (
            <Item key={item.api} item={item} />
          ))}
        </ul>
      </div>
    </div>
  );
}
