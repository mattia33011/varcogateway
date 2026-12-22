// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Api = Schemas["Api"];

/**
 * What the panel says about an address change, taken only from what the status
 * of the API says: `previousAddress`, `status` and the `reason`, with the
 * conditions read from the cluster. The contract carries no field for the step
 * Varco is at, so a step is shown as done only when something proves it, and
 * is otherwise "not reported".
 */

/**
 * - preparing: the Gateway has not accepted every resource of the new version
 *   (the reason names conditions of the cluster);
 * - verifying: the new version is under way, and the contract does not say
 *   where (the message of the reason does);
 * - failed: the preparation failed, the previous address keeps answering;
 * - ending: the API is being withdrawn or deleted, both addresses go.
 */
export type Phase = "preparing" | "verifying" | "failed" | "ending";

export type StepState =
  /** Proven. */
  | "done"
  /** What the status says Varco is waiting for. */
  | "doing"
  /** Cannot have happened yet, or is not due. */
  | "later"
  /** The status does not tell. */
  | "unknown"
  /** Does not apply to this API. */
  | "skipped";

export interface Step {
  id: "written" | "statuses" | "probe" | "removal";
  title: string;
  detail: string;
  state: StepState;
}

export interface AddressChange {
  phase: Phase;
  previous: Schemas["Address"];
  /** The address the deployed version answers at. */
  next: Schemas["Address"] | undefined;
  /** Empty once the preparation has failed: which step failed is not known. */
  steps: Step[];
}

/** After this long with both addresses answering, the previous one goes. */
export const settlingSeconds = 10;

function stepsFor(api: Api, phase: Phase): Step[] {
  if (phase === "failed" || phase === "ending") {
    return [];
  }
  const reason = api.reason;
  const conditions = (reason?.conditions?.length ?? 0) > 0;
  const protectedApi = ((api.deployed && api.deployedSpec) || api.draft)
    .protection;
  const probeAsked = reason?.code === "gatewayUnreachable";
  return [
    {
      id: "written",
      title: "New route and policy written",
      detail: "Beside the previous ones",
      // The conditions are read from resources of the new version, so they exist.
      state: conditions ? "done" : "unknown",
    },
    {
      id: "statuses",
      title: "Statuses accepted",
      detail: "Accepted and ResolvedRefs, from the Gateway",
      state: phase === "preparing" ? "doing" : "unknown",
    },
    protectedApi === "public"
      ? {
          id: "probe",
          title: "Request without a Key",
          detail: "A Public API has no check without a Key",
          state: "skipped",
        }
      : {
          id: "probe",
          title: "Request without a Key gets 401",
          detail: "A Protected API is verified by this answer",
          state:
            phase === "preparing" ? "later" : probeAsked ? "doing" : "unknown",
        },
    {
      id: "removal",
      title: "Previous address removed",
      detail: `After at least ${settlingSeconds} s with both answering`,
      // It still answers, or the status would not name it.
      state: "later",
    },
  ];
}

/** The address change under way, or null if the API has none. */
export function addressChange(api: Api): AddressChange | null {
  const previous = api.previousAddress;
  if (!previous) {
    return null;
  }
  const phase: Phase =
    api.status === "withdrawing" || api.status === "deleting"
      ? "ending"
      : api.status === "error"
        ? "failed"
        : (api.reason?.conditions?.length ?? 0) > 0
          ? "preparing"
          : "verifying";
  return {
    phase,
    previous,
    next: ((api.deployed && api.deployedSpec) || api.draft).address,
    steps: stepsFor(api, phase),
  };
}
