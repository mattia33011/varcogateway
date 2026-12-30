// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { gatewayKey } from "@/apis/spec-form";

export const findGateway = (gateways: Schemas["Gateway"][], key: string) =>
  gateways.find((gateway) => gatewayKey(gateway) === key);

/**
 * What the panel offers for a draft on a Gateway. Until a configured Gateway is
 * chosen, whatever any of them offers. Only the capabilities count: never the
 * name of a driver or of a class.
 */
export function capabilitiesFor(
  gateways: Schemas["Gateway"][],
  key: string,
): Schemas["Capabilities"] {
  const chosen = findGateway(gateways, key);
  if (chosen) {
    return chosen.capabilities;
  }
  const all = gateways.map((gateway) => gateway.capabilities);
  return {
    protectedApis: all.some((item) => item.protectedApis),
    externalBackends: all.some((item) => item.externalBackends),
    rateLimitUnits: [...new Set(all.flatMap((item) => item.rateLimitUnits))],
    rateLimitPerReplica: all.some((item) => item.rateLimitPerReplica),
    rateLimitShared: all.some((item) => item.rateLimitShared),
    cors: all.some((item) => item.cors),
    trafficMetrics: all.some((item) => item.trafficMetrics),
  };
}
