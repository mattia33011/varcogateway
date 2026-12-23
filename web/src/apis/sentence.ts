// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { isStopped, stateOf } from "@/apis/list";

type Api = Schemas["Api"];

const people = (count: number) =>
  count === 1 ? "the Consumer below" : `the ${count} Consumers below`;

/**
 * The state of an API in a sentence: what it does now, taken only from what the
 * server says. What to do about it is on the page.
 */
export function sentenceOf(api: Api, outdated: boolean): string {
  const state = stateOf(api);
  if (outdated) {
    return "Unknown. The API could not be read again, so what works now is not known.";
  }
  switch (state) {
    case "ready":
      if (api.protection === "public") {
        return "Ready, and Public: anyone who reaches the address can call it, without a Key.";
      }
      return api.access.length === 0
        ? "Ready. The Gateway turned away a call without a Key, and nobody has access yet."
        : `Ready. The Gateway turned away a call without a Key, so this API is open only to ${people(api.access.length)}.`;
    case "waiting":
      return api.previousAddress
        ? "Moving to a new address. The previous one still answers."
        : "Waiting for the cluster to catch up.";
    case "error":
      if (isStopped(api)) {
        return api.reason?.code === "foreignPolicy"
          ? "Stopped, to keep it safe. A policy that is not Varco’s lets calls through without a Key, so Varco took the route away."
          : "Stopped, to keep it safe. A call without a Key got through, so Varco took the route away.";
      }
      return api.previousAddress
        ? "In error. The previous address still answers."
        : "In error. The cause, and what to do, are below.";
    case "withdrawing":
      return "Being withdrawn. It may still answer until the cluster has caught up.";
    case "deleting":
      return "Being deleted. It stays in the list until the route, the protection and the Accesses are gone.";
    case "draft":
      return api.deployBlockers.length === 0
        ? "A draft. Nobody can reach it until you deploy it."
        : "A draft. Nobody can reach it, and something is missing before you can deploy it.";
    case "unknown":
      return "Unknown. It is deployed, and the cluster has not said how it is.";
  }
}
