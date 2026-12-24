// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { externalHostRefusal } from "@/apis/spec-form";
import type { MockState } from "@/mocks/state";

type Spec = Schemas["ApiSpec"];
type Reason = Schemas["Reason"];

/** A namespace that is allowed, but still lacks its ReferenceGrant. */
const ungranted = "analytics";

const referenceGrant = (
  namespace: string,
) => `apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata:
  name: varco
  namespace: ${namespace}
spec:
  from:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      namespace: varco
  to:
    - group: ""
      kind: Service
`;

export const allowedNamespace = (state: MockState, namespace: string) =>
  namespace === ungranted ||
  state.backendServices.some((service) => service.namespace === namespace);

export const gatewayOf = (state: MockState, ref: Schemas["GatewayRef"]) =>
  state.gateways.find(
    (item) => item.namespace === ref.namespace && item.name === ref.name,
  );

export const sameAddress = (a?: Schemas["Address"], b?: Schemas["Address"]) =>
  a?.gateway?.namespace === b?.gateway?.namespace &&
  a?.gateway?.name === b?.gateway?.name &&
  a?.host === b?.host &&
  a?.pathPrefix === b?.pathPrefix;

const missing = (field: string, what: string): Reason => ({
  code: "incomplete",
  message: `The ${what} is missing.`,
  field,
});

function addressBlockers(spec: Spec): Reason[] {
  const { address } = spec;
  if (!address) {
    return [missing("address", "address")];
  }
  const found: Reason[] = [];
  if (!address.gateway) {
    found.push(missing("address.gateway", "Gateway"));
  }
  if (!address.host) {
    found.push(missing("address.host", "host"));
  }
  if (!address.pathPrefix) {
    found.push(missing("address.pathPrefix", "path prefix"));
  }
  return found;
}

function backendBlockers({ backend }: Spec): Reason[] {
  if (!backend) {
    return [missing("backend", "backend")];
  }
  if (backend.type === "external") {
    return [
      ...(backend.external?.host
        ? []
        : [missing("backend.external.host", "external host")]),
      ...(backend.external?.port
        ? []
        : [missing("backend.external.port", "external port")]),
      ...(backend.external?.host && externalHostRefusal(backend.external.host)
        ? [
            {
              code: "invalidResource" as const,
              message: externalHostRefusal(backend.external.host)!,
              field: "backend.external.host",
            },
          ]
        : []),
    ];
  }
  // Without a namespace, the Service is in that of Varco.
  const { namespace, name, port } = backend.service ?? {};
  const found: Reason[] = [];
  if (!name) {
    found.push(missing("backend.service.name", "service name"));
  }
  if (!port) {
    found.push(missing("backend.service.port", "service port"));
  }
  if (namespace === ungranted) {
    found.push({
      code: "referenceGrantMissing",
      message: `The namespace ${namespace} has no ReferenceGrant for Varco.`,
      field: "backend.service.namespace",
      referenceGrantYaml: referenceGrant(namespace),
    });
  }
  return found;
}

function capabilityBlockers(state: MockState, spec: Spec): Reason[] {
  const ref = spec.address?.gateway;
  const capabilities = ref && gatewayOf(state, ref)?.capabilities;
  if (!capabilities) {
    return [];
  }
  const unsupported = (field: string, what: string): Reason => ({
    code: "capabilityUnsupported",
    message: `The Gateway does not offer ${what}.`,
    field,
  });
  const found: Reason[] = [];
  if (spec.protection === "protected" && !capabilities.protectedApis) {
    found.push(unsupported("protection", "protected APIs"));
  }
  if (spec.backend?.type === "external" && !capabilities.externalBackends) {
    found.push(unsupported("backend.type", "external backends"));
  }
  if (
    spec.rateLimit &&
    !capabilities.rateLimitUnits.includes(spec.rateLimit.unit)
  ) {
    found.push(unsupported("rateLimit", "this rate limit"));
  }
  if (spec.cors && !capabilities.cors) {
    found.push(unsupported("cors", "CORS settings"));
  }
  return found;
}

/** Deployed APIs hold their address; a draft is only warned. */
export function conflicts(state: MockState, name: string, spec: Spec) {
  if (!spec.address?.host || !spec.address.pathPrefix) {
    return [];
  }
  return state.apis
    .filter(
      (api) =>
        api.name !== name &&
        api.deployed &&
        sameAddress(api.deployedSpec?.address, spec.address),
    )
    .map((api): Reason => ({
      code: "addressConflict",
      message: `The API ${api.name} already uses this address.`,
      field: "address.pathPrefix",
    }));
}

export const deployBlockers = (state: MockState, name: string, spec: Spec) => [
  ...addressBlockers(spec),
  ...backendBlockers(spec),
  ...capabilityBlockers(state, spec),
  ...conflicts(state, name, spec),
];

/**
 * What keeps a draft from being saved: only what is filled in is judged. The
 * fields are paths inside the request body, as the backend names them.
 */
export function draftErrors(state: MockState, spec: Spec) {
  const errors: { field: string; message: string }[] = [];
  const { gateway, host, pathPrefix } = spec.address ?? {};
  const hosts = gateway && gatewayOf(state, gateway)?.hosts;
  if (host && hosts && !hosts.some((item) => item.name === host)) {
    errors.push({
      field: "draft.address.host",
      message: "This host is not allowed on the Gateway.",
    });
  }
  if (pathPrefix && !pathPrefix.startsWith("/")) {
    errors.push({
      field: "draft.address.pathPrefix",
      message: "Start with a slash.",
    });
  }
  const namespace = spec.backend?.service?.namespace;
  if (
    spec.backend?.type === "service" &&
    namespace &&
    !allowedNamespace(state, namespace)
  ) {
    errors.push({
      field: "draft.backend.service.namespace",
      message: "Backends in this namespace are not allowed.",
    });
  }
  return errors;
}

export const canonical = (value: unknown): string =>
  JSON.stringify(value, (_key, item: unknown) =>
    item && typeof item === "object" && !Array.isArray(item)
      ? Object.fromEntries(Object.entries(item).sort())
      : item,
  );

/** Brings what a list shows in line with the draft and the deployed version. */
export function refresh(state: MockState, api: Schemas["Api"]) {
  const shown = api.deployedSpec ?? api.draft;
  api.pendingChanges =
    api.deployedSpec !== undefined &&
    canonical(api.draft) !== canonical(api.deployedSpec);
  api.protection = shown.protection;
  if (shown.address) {
    api.address = shown.address;
  } else {
    delete api.address;
  }
  if (shown.backend) {
    api.backend = shown.backend;
  } else {
    delete api.backend;
  }
  if (shown.rateLimit) {
    api.rateLimit = shown.rateLimit;
  } else {
    delete api.rateLimit;
  }
  api.warnings = conflicts(state, api.name, api.draft);
  api.deployBlockers = deployBlockers(state, api.name, api.draft);
}
