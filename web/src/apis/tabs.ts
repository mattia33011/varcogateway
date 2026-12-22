// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useSearchParams } from "react-router";

export const tabs = [
  { value: "overview", label: "Overview" },
  { value: "configuration", label: "Configuration" },
  { value: "access", label: "Access" },
  { value: "advanced", label: "Advanced" },
] as const;
export type Tab = (typeof tabs)[number]["value"];

/** The tab named in the address, so that reloading and going back find it. */
export function useTab(): Tab {
  const [params] = useSearchParams();
  return (
    tabs.find((tab) => tab.value === params.get("tab"))?.value ?? "overview"
  );
}
