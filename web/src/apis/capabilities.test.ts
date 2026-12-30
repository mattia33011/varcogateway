// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { capabilitiesFor } from "@/apis/capabilities";
import { createState } from "@/mocks/state";

const { gateways } = createState();
const bare = {
  protectedApis: false,
  externalBackends: false,
  rateLimitUnits: [],
  cors: false,
};

describe("capabilities", () => {
  it("are those of the chosen Gateway", () => {
    expect(capabilitiesFor(gateways, "gateways/internal")).toMatchObject(bare);
  });

  it("do not depend on the name of the driver", () => {
    const renamed = gateways.map((gateway) => ({
      ...gateway,
      driver: "anything",
    }));
    expect(capabilitiesFor(renamed, "gateways/public")).toEqual(
      capabilitiesFor(gateways, "gateways/public"),
    );
  });

  it.each(["", "gateways/removed"])(
    "are what any Gateway offers when %j is chosen",
    (key) => {
      expect(capabilitiesFor(gateways, key)).toMatchObject({
        protectedApis: true,
        externalBackends: true,
        rateLimitUnits: ["second", "minute"],
        rateLimitPerReplica: true,
        rateLimitShared: false,
        cors: true,
      });
    },
  );

  it("are none without Gateways", () => {
    expect(capabilitiesFor([], "")).toMatchObject(bare);
  });
});
