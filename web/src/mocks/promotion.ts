// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { gatewayKey } from "@/apis/spec-form";
import type { MockState } from "@/mocks/state";

type Api = Schemas["Api"];
type Spec = Schemas["ApiSpec"];

const shown = (api: Api) => api.deployedSpec ?? api.draft;

function environmentOf(state: MockState, api: Api) {
  const key = gatewayKey(shown(api).address?.gateway);
  return state.gateways.find((item) => gatewayKey(item) === key)?.environment;
}

const text = (value: unknown) => JSON.stringify(value) ?? "";

function differences(a: Spec, b: Spec): Schemas["PromotedField"][] {
  const same: Record<Schemas["PromotedField"], boolean> = {
    pathPrefix: a.address?.pathPrefix === b.address?.pathPrefix,
    rewritePrefix: a.rewritePrefix === b.rewritePrefix,
    protection: a.protection === b.protection,
    rateLimit: text(a.rateLimit) === text(b.rateLimit),
    timeoutSeconds: a.timeoutSeconds === b.timeoutSeconds,
  };
  return (Object.keys(same) as Schemas["PromotedField"][]).filter(
    (field) => !same[field],
  );
}

const blockedBy = (api: Api) =>
  !api.deployedSpec
    ? "The API is not deployed: only what is deployed is promoted."
    : api.status !== "ready"
      ? "The API is not ready: only an API that works is promoted."
      : undefined;

function promotionOf(
  state: MockState,
  api: Api,
): Schemas["Promotion"] | undefined {
  const order = state.me.environments ?? [];
  const own = environmentOf(state, api);
  const next = own && order[order.indexOf(own) + 1];
  if (!next) {
    return undefined;
  }
  const there = state.apis.filter(
    (other) => other !== api && environmentOf(state, other) === next,
  );
  const following = there.filter(
    ({ promotedFrom }) => promotedFrom?.apiName === api.name,
  );
  const linked = following.length > 0;
  const blocked = blockedBy(api);
  const live = api.deployedSpec ?? { protection: "protected" };
  return {
    environment: next,
    ...(blocked ? { blocked } : { sourceRevision: text(api.deployedSpec) }),
    targets: (linked
      ? following
      : there.filter(({ promotedFrom }) => !promotedFrom)
    ).map((target) => ({
      apiName: target.name,
      linked,
      deployed: target.deployed,
      draftRevision: target.draftRevision,
      differences: differences(live, shown(target)),
      draftDifferences: differences(live, target.draft),
    })),
  };
}

/** Brings what the APIs say about environments in line with everything else. */
export function refreshEnvironments(state: MockState) {
  if (!state.me.environments) {
    return;
  }
  for (const api of state.apis) {
    const environment = environmentOf(state, api);
    delete api.environment;
    delete api.promotion;
    if (environment) {
      api.environment = environment;
    }
    const promotion = promotionOf(state, api);
    if (promotion) {
      api.promotion = promotion;
    }
    if (api.promotedFrom) {
      const { apiName } = api.promotedFrom;
      const source = state.apis.find(({ name }) => name === apiName);
      const from = source && environmentOf(state, source);
      api.promotedFrom = {
        apiName,
        ...(from && { environment: from }),
        exists: source !== undefined,
        deployed: source?.deployedSpec !== undefined,
        differences: source?.deployedSpec
          ? differences(source.deployedSpec, shown(api))
          : [],
      };
    }
  }
}

/** The draft that a promotion leaves. */
export const promotedDraft = (from: Spec, to: Spec): Spec => {
  const draft: Spec = {
    ...to,
    address: { ...to.address },
    protection: from.protection,
  };
  delete draft.rewritePrefix;
  delete draft.rateLimit;
  delete draft.timeoutSeconds;
  return {
    ...draft,
    address: {
      ...draft.address,
      ...(from.address?.pathPrefix && { pathPrefix: from.address.pathPrefix }),
    },
    ...(from.rewritePrefix !== undefined && {
      rewritePrefix: from.rewritePrefix,
    }),
    ...(from.rateLimit && { rateLimit: from.rateLimit }),
    ...(from.timeoutSeconds && { timeoutSeconds: from.timeoutSeconds }),
  };
};
