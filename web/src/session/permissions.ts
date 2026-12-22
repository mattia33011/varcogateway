// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";

import type { Schemas } from "@/api/client";
import { meQuery } from "@/api/queries";

export type Action = Schemas["Action"];

/**
 * What a control needs: an action of the contract, or `owner` for what the
 * owner of an application does with its Keys, which needs no action: the
 * backend answers `notOwner` to anyone else.
 */
export type Gate = Action | "owner";

export const notAllowed = "You do not have permission to do this.";

/**
 * Whether GET /me lists an action as allowed. The backend decides: the panel
 * never works it out from users, groups or RBAC.
 */
export function useCan(action: Gate) {
  // The session gate keeps the answer fresh.
  const { data } = useQuery({ ...meQuery, staleTime: Infinity });
  return action === "owner" || (data?.actions.includes(action) ?? false);
}
