// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { useSearchParams } from "react-router";

/**
 * The search of a list, kept in the address of the list so that a reload and
 * the back button find it, and kept here while something is open next to it.
 */
export function useListSearch(onList: boolean) {
  const [params, setParams] = useSearchParams();
  const [kept, setKept] = useState(() =>
    onList ? (params.get("q") ?? "") : "",
  );
  const search = onList ? (params.get("q") ?? "") : kept;
  if (kept !== search) {
    setKept(search);
  }
  return [
    search,
    (next: string) => {
      setKept(next);
      if (onList) {
        // At once, or the cursor of the search field would jump.
        setParams(next ? { q: next } : {}, { replace: true, flushSync: true });
      }
    },
  ] as const;
}
