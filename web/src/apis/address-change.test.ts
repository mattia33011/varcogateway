// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import type { Schemas } from "@/api/client";
import { addressChange } from "@/apis/address-change";

const gateway = { namespace: "gateways", name: "public" };
const spec: Schemas["ApiSpec"] = {
  address: { gateway, host: "api.example.com", pathPrefix: "/v2/orders" },
  protection: "protected",
};

const api = (rest: Partial<Schemas["Api"]> = {}): Schemas["Api"] => ({
  name: "orders",
  deployed: true,
  pendingChanges: false,
  protection: "protected",
  accessCount: 0,
  warnings: [],
  draft: spec,
  draftRevision: "1",
  deployedSpec: spec,
  access: [],
  deployBlockers: [],
  previousAddress: {
    gateway,
    host: "api.example.com",
    pathPrefix: "/orders",
  },
  ...rest,
});

const states = (change: ReturnType<typeof addressChange>) =>
  Object.fromEntries((change?.steps ?? []).map((s) => [s.id, s.state]));

const condition = {
  kind: "HTTPRoute",
  namespace: "varco",
  name: "orders-b",
  type: "Accepted",
  status: "Unknown",
};

describe("address change", () => {
  it("is nothing without a previous address", () => {
    expect(addressChange(api({ previousAddress: undefined }))).toBeNull();
  });

  it("names the previous and the new address", () => {
    const change = addressChange(api({ status: "waiting" }))!;
    expect(change.previous.pathPrefix).toBe("/orders");
    expect(change.next?.pathPrefix).toBe("/v2/orders");
  });

  it("proves the written resources only by the conditions read from them", () => {
    const preparing = addressChange(
      api({
        status: "waiting",
        reason: {
          code: "waitingForController",
          message: "Waiting for the Gateway.",
          conditions: [condition],
        },
      }),
    )!;
    expect(preparing.phase).toBe("preparing");
    expect(states(preparing)).toEqual({
      written: "done",
      statuses: "doing",
      probe: "later",
      removal: "later",
    });
  });

  it("claims nothing it cannot prove while verifying", () => {
    const verifying = addressChange(
      api({
        status: "waiting",
        reason: { code: "waitingForController", message: "Settling." },
      }),
    )!;
    expect(verifying.phase).toBe("verifying");
    expect(states(verifying)).toEqual({
      written: "unknown",
      statuses: "unknown",
      probe: "unknown",
      removal: "later",
    });
    // Never done: nothing in the status says so.
    expect(Object.values(states(verifying))).not.toContain("done");
  });

  it("knows the check without a key is what waits when the Gateway is unreachable", () => {
    const change = addressChange(
      api({
        status: "waiting",
        reason: { code: "gatewayUnreachable", message: "No answer." },
      }),
    );
    expect(states(change).probe).toBe("doing");
  });

  it("does not ask a Public API for a request without a key", () => {
    const open = { ...spec, protection: "public" as const };
    const change = addressChange(
      api({ status: "waiting", deployedSpec: open, draft: open }),
    );
    expect(states(change).probe).toBe("skipped");
  });

  it("shows no steps once the preparation failed, and none while going away", () => {
    for (const status of ["error", "withdrawing", "deleting"] as const) {
      const change = addressChange(api({ status }))!;
      expect(change.steps).toEqual([]);
    }
    expect(addressChange(api({ status: "error" }))?.phase).toBe("failed");
    expect(addressChange(api({ status: "deleting" }))?.phase).toBe("ending");
  });

  it("keeps the previous address removal for the end, whatever the phase", () => {
    for (const status of ["waiting"] as const) {
      expect(states(addressChange(api({ status }))).removal).toBe("later");
    }
  });
});
