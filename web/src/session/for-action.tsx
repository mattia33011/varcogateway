// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { Navigate } from "react-router";

import { useCan, type Action } from "@/session/permissions";

/**
 * A screen for who may do an action. Anyone else is sent to the APIs, as
 * `ForLevel` does, so that a screen with no way in is not reached by its
 * address either.
 */
export function ForAction({
  action,
  children,
}: {
  action: Action;
  children: ReactNode;
}) {
  const allowed = useCan(action);
  return allowed ? children : <Navigate to="/apis" replace />;
}
