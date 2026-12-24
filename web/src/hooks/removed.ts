// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";
import { useLocation, useNavigate } from "react-router";

/**
 * Leaves the page of something that was open and no longer exists, whoever
 * deleted it, for its list, which says so. Tells whether it is leaving.
 */
export function useLeaveWhenGone(gone: boolean, list: string, name: string) {
  const navigate = useNavigate();
  useEffect(() => {
    if (gone) {
      void navigate(list, { replace: true, state: { removed: name } });
    }
  }, [gone, list, name, navigate]);
  return gone;
}

/** What the page before this one showed, if it left because that was deleted. */
export function useRemoved() {
  const state: unknown = useLocation().state;
  return state !== null &&
    typeof state === "object" &&
    "removed" in state &&
    typeof state.removed === "string"
    ? state.removed
    : undefined;
}
