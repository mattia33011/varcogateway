// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { CircleArrowUpIcon } from "lucide-react";
import { Link } from "react-router";

import { meQuery } from "@/api/queries";

/** The version of Varco and, for who can do something about it, a newer one. */
export function VarcoVersion() {
  const { data } = useQuery(meQuery);
  if (!data) {
    return null;
  }
  const { version, update, level, canEnter } = data;
  const label = /^\d/.test(version) ? `v${version}` : version;
  const operator = canEnter && level === "operator";
  return (
    <div className="flex flex-col items-center gap-1 text-center text-xs">
      {update && (
        <Link
          to="/releases"
          title={`Varco ${update.version} is available`}
          aria-label={`Update to ${update.version}`}
          className="flex min-h-11 flex-col items-center justify-center gap-1 rounded-xl px-2 font-semibold underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-current"
        >
          <CircleArrowUpIcon aria-hidden className="size-4" />
          Update to {update.version}
        </Link>
      )}
      {operator ? (
        <Link
          to="/releases"
          title="View release notes"
          aria-label={`Varco ${label}, release notes`}
          className="rounded-md px-1 wrap-anywhere underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-current"
        >
          {label}
        </Link>
      ) : (
        <p className="wrap-anywhere">
          <span className="sr-only">Varco </span>
          {label}
        </p>
      )}
    </div>
  );
}
