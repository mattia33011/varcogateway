// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { bucketOf, type Bucket } from "@/apis/list";

type Api = Schemas["ApiSummary"];

/** How many APIs are in each group, for the card and its bar. */
export function apiTotals(apis: Api[]): Record<Bucket, number> & {
  total: number;
} {
  const totals = {
    ready: 0,
    waiting: 0,
    error: 0,
    draft: 0,
    total: apis.length,
  };
  for (const api of apis) {
    totals[bucketOf(api)] += 1;
  }
  return totals;
}

const keyStates = [
  ["active", "active"],
  ["waiting", "waiting"],
  ["error", "in error"],
  ["revoking", "being revoked"],
  ["expired", "expired"],
] as const;

/**
 * The Consumers that are not being deleted, and their Keys by status. A revoked
 * Key is removed, so there is no count of revoked ones: those on their way out
 * are the ones being revoked.
 */
export function keyTotals(consumers: Schemas["Consumer"][]) {
  const live = consumers.filter((consumer) => !consumer.deleting);
  const keys = live.flatMap((consumer) => consumer.keys);
  const parts = keyStates
    .map(([status, label]) => ({
      count: keys.filter((key) => key.status === status).length,
      label,
    }))
    // Active is always told, even when it is none.
    .filter(({ count, label }) => count > 0 || label === "active");
  return { consumers: live.length, parts };
}

/** The Gateways, the drivers they use and how many cannot be used now. */
export function gatewayTotals(gateways: Schemas["Gateway"][]) {
  return {
    count: gateways.length,
    drivers: [...new Set(gateways.map((gateway) => gateway.driver))],
    unavailable: gateways.filter((gateway) => !gateway.available).length,
  };
}

/**
 * The APIs deployed with a rate limit. Whether the limit is counted by each
 * replica of the proxy is read from the Gateways of those APIs, or from any
 * Gateway for an API whose Gateway is not among them.
 */
export function rateLimitTotals(apis: Api[], gateways: Schemas["Gateway"][]) {
  const limited = apis.filter((api) => api.deployed && api.rateLimit);
  const perReplica = limited.some((api) => {
    const ref = api.address?.gateway;
    const own = gateways.find(
      (gateway) =>
        gateway.namespace === ref?.namespace && gateway.name === ref?.name,
    );
    return own
      ? own.capabilities.rateLimitPerReplica
      : gateways.some((gateway) => gateway.capabilities.rateLimitPerReplica);
  });
  return { count: limited.length, perReplica };
}

export type ForeignPolicy = {
  api: string;
  /** `Kind namespace/name` when the status says it. */
  policy: string | undefined;
  message: string;
};

/** The APIs in error because of a policy that Varco did not create. */
export function foreignPolicies(apis: Api[]): ForeignPolicy[] {
  return apis
    .filter(
      (api) => api.status === "error" && api.reason?.code === "foreignPolicy",
    )
    .map((api) => {
      const found = api.reason?.conditions?.[0];
      return {
        api: api.name,
        policy: found && `${found.namespace}/${found.name}`,
        message: api.reason?.message ?? "",
      };
    });
}
