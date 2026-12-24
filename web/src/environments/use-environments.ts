// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { meQuery } from "@/api/queries";

const none: string[] = [];

/** The environments in the order of promotion; empty when there are none. */
export function useEnvironments() {
  return useQuery(meQuery).data?.environments ?? none;
}

const storageKey = "varco-environment";

/** The environment the lists are narrowed to, kept for the tab. */
export function useChosenEnvironment() {
  const environments = useEnvironments();
  const [kept, setKept] = useState(
    () => window.sessionStorage.getItem(storageKey) ?? "",
  );
  // One that was taken out of the configuration narrows nothing.
  const chosen = environments.includes(kept) ? kept : "";
  return {
    environments,
    chosen,
    choose: (next: string) => {
      setKept(next);
      window.sessionStorage.setItem(storageKey, next);
    },
    /** What has no environment yet is always shown: it is still to be placed. */
    shows: (environment: string | undefined) =>
      !chosen || !environment || environment === chosen,
  };
}
