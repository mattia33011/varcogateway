// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import type { Schemas } from "@/api/client";
import {
  apiTotals,
  foreignPolicies,
  gatewayTotals,
  keyTotals,
  rateLimitTotals,
} from "@/apis/summary";

function api(
  name: string,
  rest: Partial<Schemas["ApiSummary"]> = {},
): Schemas["ApiSummary"] {
  return {
    name,
    deployed: true,
    status: "ready",
    pendingChanges: false,
    protection: "protected",
    accessCount: 0,
    warnings: [],
    ...rest,
  };
}

function gateway(
  name: string,
  rest: Partial<Schemas["Gateway"]> = {},
  perReplica = false,
): Schemas["Gateway"] {
  return {
    namespace: "gateways",
    name,
    gatewayClass: "class",
    driver: "agentgateway",
    available: true,
    hosts: [],
    capabilities: {
      protectedApis: true,
      externalBackends: true,
      rateLimitUnits: ["second"],
      trafficMetrics: false,
      cors: true,
      rateLimitPerReplica: perReplica,
      rateLimitShared: false,
    },
    ...rest,
  };
}

const key = (status: Schemas["Key"]["status"]): Schemas["Key"] => ({
  id: status,
  prefix: "vk_x",
  createdAt: "2026-10-02T09:12:00Z",
  status,
});

describe("summary of the list", () => {
  it("counts the APIs by group, drafts included in the total", () => {
    expect(
      apiTotals([
        api("a"),
        api("b"),
        api("c", { status: "waiting" }),
        api("d", { status: "deleting" }),
        api("e", { status: "error" }),
        api("f", { deployed: false, status: undefined }),
      ]),
    ).toEqual({ total: 6, ready: 2, waiting: 2, error: 1, draft: 1 });
    expect(apiTotals([])).toEqual({
      total: 0,
      ready: 0,
      waiting: 0,
      error: 0,
      draft: 0,
    });
  });

  it("counts Consumers and the Keys by status, without those being deleted", () => {
    const totals = keyTotals([
      {
        name: "a",
        deleting: false,
        keys: [key("active"), key("revoking")],
        apis: [],
      },
      {
        name: "b",
        deleting: false,
        keys: [key("active"), key("error")],
        apis: [],
      },
      { name: "c", deleting: true, keys: [key("active")], apis: [] },
    ]);
    expect(totals.consumers).toBe(2);
    expect(totals.parts).toEqual([
      { count: 2, label: "active" },
      { count: 1, label: "in error" },
      { count: 1, label: "being revoked" },
    ]);
    expect(keyTotals([]).parts).toEqual([{ count: 0, label: "active" }]);
  });

  it("counts the Gateways, their drivers and those not available", () => {
    expect(
      gatewayTotals([
        gateway("a"),
        gateway("b", { available: false }),
        gateway("c", { driver: "core" }),
      ]),
    ).toEqual({ count: 3, drivers: ["agentgateway", "core"], unavailable: 1 });
  });

  it("counts the rate limits of deployed APIs, and says if they are per replica", () => {
    const limit = { requests: 5, unit: "second" } as const;
    const on = (name: string) => ({ gateway: { namespace: "gateways", name } });
    const gateways = [gateway("one", {}, true), gateway("two")];
    expect(
      rateLimitTotals(
        [
          api("a", { rateLimit: limit, address: on("one") }),
          api("b", { rateLimit: limit, deployed: false }),
          api("c"),
        ],
        gateways,
      ),
    ).toEqual({ count: 1, perReplica: true });
    expect(
      rateLimitTotals(
        [api("a", { rateLimit: limit, address: on("two") })],
        gateways,
      ),
    ).toEqual({ count: 1, perReplica: false });
    expect(
      rateLimitTotals([api("a", { rateLimit: limit })], gateways).perReplica,
    ).toBe(true);
    expect(rateLimitTotals([], gateways)).toEqual({
      count: 0,
      perReplica: false,
    });
  });

  it("finds the APIs in error because of a policy of others", () => {
    expect(
      foreignPolicies([
        api("ok"),
        api("other", {
          status: "error",
          reason: { code: "probeFailed", message: "x" },
        }),
        api("one", {
          status: "error",
          reason: {
            code: "foreignPolicy",
            message: "Open.",
            conditions: [
              {
                kind: "Policy",
                namespace: "pay",
                name: "open",
                type: "T",
                status: "True",
              },
            ],
          },
        }),
        api("two", {
          status: "error",
          reason: { code: "foreignPolicy", message: "Named here." },
        }),
      ]),
    ).toEqual([
      { api: "one", policy: "pay/open", message: "Open." },
      { api: "two", policy: undefined, message: "Named here." },
    ]);
  });
});
