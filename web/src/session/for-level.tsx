// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Navigate } from "react-router";

import { meQuery } from "@/api/queries";

/**
 * The screen of the level of the person. A level without a screen for this
 * address is sent to the APIs, which both have: a Developer never reaches an
 * Operator screen, not even by typing its address.
 */
export function ForLevel({
  developer,
  operator,
}: {
  developer?: ReactNode;
  operator?: ReactNode;
}) {
  // Inside the session gate, so the answer is already known.
  const { data } = useQuery(meQuery);
  if (!data) {
    return null;
  }
  const screen = data.level === "developer" ? developer : operator;
  return screen ?? <Navigate to="/apis" replace />;
}
