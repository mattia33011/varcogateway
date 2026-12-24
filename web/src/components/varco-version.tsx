// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { CircleArrowUpIcon } from "lucide-react";

import { meQuery } from "@/api/queries";

/** The version of Varco and, for who can do something about it, a newer one. */
export function VarcoVersion() {
  const { data } = useQuery(meQuery);
  if (!data) {
    return null;
  }
  const { version, update } = data;
  return (
    <div className="flex flex-col items-center gap-1 text-center text-xs">
      {update && (
        <a
          href={update.url}
          target="_blank"
          rel="noreferrer"
          title={`Varco ${update.version} is available`}
          aria-label={`Update to ${update.version}, opens in a new tab`}
          className="flex min-h-11 flex-col items-center justify-center gap-1 rounded-xl px-2 font-semibold underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-current"
        >
          <CircleArrowUpIcon aria-hidden className="size-4" />
          Update to {update.version}
        </a>
      )}
      <p className="wrap-anywhere">
        <span className="sr-only">Varco </span>
        {/^\d/.test(version) ? `v${version}` : version}
      </p>
    </div>
  );
}
