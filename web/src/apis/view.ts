// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useSearchParams } from "react-router";

/**
 * What the page of an API shows, named in the address so that reloading and
 * going back find it: the API itself, its settings, its YAML, a test request,
 * its traffic. The values are
 * the ones of older links; those to the Accesses lead to the API, where they
 * are now.
 */
export type View =
  "overview" | "configuration" | "advanced" | "test" | "traffic";

export function useView(): View {
  const [params] = useSearchParams();
  const tab = params.get("tab");
  return tab === "configuration" ||
    tab === "advanced" ||
    tab === "test" ||
    tab === "traffic"
    ? tab
    : "overview";
}
