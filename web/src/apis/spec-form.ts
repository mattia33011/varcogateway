// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";

type Spec = Schemas["ApiSpec"];

/** The draft as the fields of the form hold it: text, empty when absent. */
export interface FormValues {
  /** "namespace/name". */
  gateway: string;
  host: string;
  pathPrefix: string;
  backendType: Schemas["Backend"]["type"];
  serviceNamespace: string;
  serviceName: string;
  servicePort: string;
  externalHost: string;
  externalPort: string;
  externalTls: "true" | "false";
  protection: Schemas["Protection"];
  limitRequests: string;
  limitUnit: Schemas["RateLimitUnit"];
  /** Lists, separated by commas. Without origins there are no CORS settings. */
  corsOrigins: string;
  corsMethods: string;
  corsHeaders: string;
  /** What becomes of the path prefix; the spec has only `rewritePrefix`. */
  pathMode: "keep" | "remove" | "replace";
  /** Only for "replace". */
  rewritePrefix: string;
  timeoutSeconds: string;
}

export type Field = keyof FormValues;
export type FieldErrors = Partial<Record<Field, string>>;

/** In the order of the form, which differences and errors follow. */
export const fields: Field[] = [
  "gateway",
  "host",
  "pathPrefix",
  "backendType",
  "serviceNamespace",
  "serviceName",
  "servicePort",
  "externalHost",
  "externalPort",
  "externalTls",
  "pathMode",
  "rewritePrefix",
  "timeoutSeconds",
  "protection",
  "limitRequests",
  "limitUnit",
  "corsOrigins",
  "corsMethods",
  "corsHeaders",
];

export const fieldLabels: Record<Field, string> = {
  gateway: "Gateway",
  host: "Host",
  pathPrefix: "Path prefix",
  backendType: "Backend type",
  serviceNamespace: "Service namespace",
  serviceName: "Service name",
  servicePort: "Service port",
  externalHost: "External host",
  externalPort: "External port",
  externalTls: "TLS to the backend",
  pathMode: "Path the Backend receives",
  rewritePrefix: "New prefix",
  timeoutSeconds: "Timeout in seconds",
  protection: "Protection",
  limitRequests: "Rate limit",
  limitUnit: "Rate limit unit",
  corsOrigins: "Browser origins",
  corsMethods: "Browser methods",
  corsHeaders: "Browser headers",
};

export const gatewayKey = (gateway: Schemas["GatewayRef"] | undefined) =>
  gateway ? `${gateway.namespace}/${gateway.name}` : "";

function parseGateway(key: string): Schemas["GatewayRef"] | undefined {
  const [namespace, name] = key.split("/");
  return namespace && name ? { namespace, name } : undefined;
}

const text = (value: string | number | undefined) =>
  value === undefined ? "" : String(value);

/** Removing the prefix is written as replacing it with "/". */
const modeOf = (rewrite: string | undefined): FormValues["pathMode"] =>
  !rewrite ? "keep" : rewrite === "/" ? "remove" : "replace";

export function toForm(spec: Spec): FormValues {
  const { address, backend, cors, rateLimit, rewritePrefix } = spec;
  const pathMode = modeOf(rewritePrefix);
  return {
    gateway: gatewayKey(address?.gateway),
    host: text(address?.host),
    pathPrefix: text(address?.pathPrefix),
    backendType: backend?.type ?? "service",
    serviceNamespace: text(backend?.service?.namespace),
    serviceName: text(backend?.service?.name),
    servicePort: text(backend?.service?.port),
    externalHost: text(backend?.external?.host),
    externalPort: text(backend?.external?.port),
    externalTls: backend?.external?.tls === false ? "false" : "true",
    protection: spec.protection,
    limitRequests: text(rateLimit?.requests),
    limitUnit: rateLimit?.unit ?? "minute",
    corsOrigins: cors?.allowedOrigins.join(", ") ?? "",
    corsMethods: cors?.allowedMethods?.join(", ") ?? "",
    corsHeaders: cors?.allowedHeaders?.join(", ") ?? "",
    pathMode,
    rewritePrefix: pathMode === "replace" ? text(rewritePrefix) : "",
    timeoutSeconds: text(spec.timeoutSeconds),
  };
}

/** The keys with a value, or nothing when there is none. */
function compact<T extends object>(object: T): T | undefined {
  const entries = Object.entries(object).filter(
    ([, value]) => value !== undefined && value !== "",
  );
  return entries.length > 0 ? (Object.fromEntries(entries) as T) : undefined;
}

const number = (value: string) =>
  value.trim() ? Number(value.trim()) : undefined;

function toBackend(values: FormValues): Spec["backend"] {
  if (values.backendType === "external") {
    const external = compact({
      host: values.externalHost.trim(),
      port: number(values.externalPort),
    });
    return {
      type: "external",
      external: { ...external, tls: values.externalTls === "true" },
    };
  }
  const service = compact({
    namespace: values.serviceNamespace.trim(),
    name: values.serviceName.trim(),
    port: number(values.servicePort),
  });
  return service && { type: "service", service };
}

/** The field of the spec for the choice about the path. */
function toRewrite({ pathMode, rewritePrefix }: FormValues) {
  if (pathMode === "keep") {
    return undefined;
  }
  return pathMode === "remove" ? "/" : rewritePrefix.trim();
}

/** The items of a list typed with commas or spaces between them. */
const items = (value: string) => value.split(/[\s,]+/).filter(Boolean);

function toCors(values: FormValues): Spec["cors"] {
  const allowedOrigins = items(values.corsOrigins);
  if (allowedOrigins.length === 0) {
    return undefined;
  }
  const methods = items(values.corsMethods.toUpperCase());
  const headers = items(values.corsHeaders);
  return {
    allowedOrigins,
    ...(methods.length > 0 && {
      allowedMethods: methods as NonNullable<Schemas["Cors"]["allowedMethods"]>,
    }),
    ...(headers.length > 0 && { allowedHeaders: headers }),
  };
}

/** The draft to save. Only meaningful for values that pass `validate`. */
export function toSpec(values: FormValues): Spec {
  const requests = number(values.limitRequests);
  return {
    protection: values.protection,
    ...compact({
      address: compact({
        gateway: parseGateway(values.gateway),
        host: values.host.trim(),
        pathPrefix: values.pathPrefix.trim(),
      }),
      backend: toBackend(values),
      rateLimit:
        requests === undefined
          ? undefined
          : { requests, unit: values.limitUnit },
      cors: toCors(values),
      rewritePrefix: toRewrite(values),
      timeoutSeconds: number(values.timeoutSeconds),
    }),
  };
}

// The format rules of api/v1alpha1, which are stricter than the contract.
const label = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const hostname =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/;
const pathCharacters = /^\/([-A-Za-z0-9/._~!$&'()*+,;=:@]|%[0-9a-fA-F]{2})*$/;

function checkLabel(value: string) {
  if (value.length > 63) {
    return "Use at most 63 characters.";
  }
  return label.test(value)
    ? undefined
    : "Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.";
}

function checkHost(value: string) {
  return value.length <= 253 && hostname.test(value)
    ? undefined
    : "Use an exact lowercase host name, without wildcard, scheme or port.";
}

/**
 * The rule of ExternalHostRefusal (api/v1alpha1/external.go): what keeps the
 * proxy off itself. Localhost, and an address of loopback, "this network" or
 * link-local; a name that ends with a number must be a whole IPv4 address.
 */
export function externalHostRefusal(value: string): string | undefined {
  if (value === "localhost" || value.endsWith(".localhost")) {
    return "localhost is the proxy itself, not an external host.";
  }
  const last = value.slice(value.lastIndexOf(".") + 1);
  if (!/^[0-9]/.test(last)) {
    return undefined;
  }
  const octets = value.split(".");
  const address =
    octets.length === 4 &&
    octets.every((o) => /^(0|[1-9][0-9]{0,2})$/.test(o) && Number(o) <= 255);
  if (!address) {
    return "A host that ends with a number must be a whole IPv4 address, such as 192.0.2.10.";
  }
  const [first, second] = octets.map(Number) as [number, number];
  return first === 127 || first === 0 || (first === 169 && second === 254)
    ? "Loopback, “this network” and link-local addresses are not allowed."
    : undefined;
}

function checkExternalHost(value: string) {
  return checkHost(value) ?? externalHostRefusal(value);
}

function checkPath(value: string) {
  if (!value.startsWith("/")) {
    return "Start with a slash.";
  }
  if (value.length > 1024) {
    return "Use at most 1024 characters.";
  }
  if (!pathCharacters.test(value)) {
    return "Use only the characters of a URL path, without spaces, query or fragment.";
  }
  if (/\/\/|\/\.\.?(\/|$)/.test(value)) {
    return "Empty, “.” and “..” segments are not allowed.";
  }
  if (/%2f/i.test(value)) {
    return "An encoded slash is not allowed.";
  }
  // A Backend may decode them before it looks at the segments.
  if (/\/(\.|%2e){1,2}(\/|$)/i.test(value)) {
    return "Encoded “.” and “..” segments are not allowed.";
  }
  return /%([01][\da-f]|7f|5c)/i.test(value)
    ? "An encoded backslash or control character is not allowed."
    : undefined;
}

const whole = (max: number) => (value: string) =>
  /^\d+$/.test(value) && Number(value) >= 1 && Number(value) <= max
    ? undefined
    : `Enter a whole number from 1 to ${max}.`;

const origin =
  /^(\*|https?:\/\/[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?)$/;
const headerName = /^[A-Za-z0-9!#$%&'*+.^_|~-]{1,256}$/;
export const corsMethods = [
  "GET",
  "HEAD",
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
  "OPTIONS",
];

/** Every item valid and there once, no more than `max`, and "*" alone. */
const list =
  (max: number, check: (item: string) => string | undefined) =>
  (value: string) => {
    const all = items(value);
    for (const item of all) {
      const error = check(item);
      if (error) {
        return error;
      }
    }
    if (new Set(all).size < all.length) {
      return "The same value is there twice.";
    }
    if (all.length > max) {
      return `Use at most ${max}.`;
    }
    return all.includes("*") && all.length > 1
      ? "“*” already allows all of them: use it alone."
      : undefined;
  };

const checks: Partial<Record<Field, (value: string) => string | undefined>> = {
  host: checkHost,
  pathPrefix: checkPath,
  serviceNamespace: checkLabel,
  serviceName: checkLabel,
  servicePort: whole(65535),
  externalHost: checkExternalHost,
  externalPort: whole(65535),
  rewritePrefix: checkPath,
  // The longest duration in seconds of an HTTPRoute.
  timeoutSeconds: whole(99999),
  limitRequests: whole(2147483647),
  corsOrigins: list(64, (item) =>
    item.length <= 253 && origin.test(item)
      ? undefined
      : `“${item}” is not an origin: write it as https://app.example.com, without a path.`,
  ),
  corsMethods: list(7, (item) =>
    corsMethods.includes(item)
      ? undefined
      : `“${item}” is not one of ${corsMethods.join(", ")}.`,
  ),
  corsHeaders: list(63, (item) =>
    headerName.test(item) ? undefined : `“${item}” is not a header name.`,
  ),
};

/** The values without what is not used: the other backend, a unit alone. */
function used(values: FormValues): Record<Field, string> {
  const result: Record<Field, string> = { ...values };
  for (const field of fields) {
    result[field] = result[field].trim();
  }
  const external = values.backendType === "external";
  if (external) {
    result.serviceNamespace = result.serviceName = result.servicePort = "";
  } else {
    result.externalHost = result.externalPort = result.externalTls = "";
    if (!toBackend(values)) {
      result.backendType = "";
    }
  }
  if (values.pathMode !== "replace") {
    result.rewritePrefix = "";
  } else if (result.rewritePrefix === "/") {
    result.pathMode = "remove";
    result.rewritePrefix = "";
  }
  if (!result.limitRequests) {
    result.limitUnit = "";
  }
  result.corsOrigins = items(values.corsOrigins).join(", ");
  result.corsMethods = result.corsOrigins
    ? items(values.corsMethods.toUpperCase()).join(", ")
    : "";
  result.corsHeaders = result.corsOrigins
    ? items(values.corsHeaders).join(", ")
    : "";
  return result;
}

/**
 * Completeness is not asked for: a draft may be saved with fields empty. Only a
 * prefix to replace with nothing said is refused: it would be saved as kept.
 */
export function validate(values: FormValues): FieldErrors {
  const present = used(values);
  const errors: FieldErrors = {};
  for (const field of fields) {
    const value = present[field];
    const error = value ? checks[field]?.(value) : undefined;
    if (error) {
      errors[field] = error;
    }
  }
  if (present.pathMode === "replace" && !present.rewritePrefix) {
    errors.rewritePrefix = "Enter the path that replaces the prefix.";
  }
  return errors;
}

export function changedFields(from: FormValues, to: FormValues) {
  const before = used(from);
  const after = used(to);
  return fields.filter((field) => before[field] !== after[field]);
}

export const sameSpec = (a: FormValues, b: FormValues) =>
  changedFields(a, b).length === 0;

export const sameValues = (a: FormValues, b: FormValues) =>
  fields.every((field) => a[field] === b[field]);

export const pathModes: Record<FormValues["pathMode"], string> = {
  keep: "Keep the path",
  remove: "Remove the prefix",
  replace: "Replace the prefix",
};

/** A value in words, as used in lists of differences. */
export function describeValue(values: FormValues, field: Field) {
  const value = used(values)[field];
  if (!value) {
    return "None";
  }
  switch (field) {
    case "protection":
      return value === "public" ? "Public" : "Protected";
    case "backendType":
      return value === "external" ? "External host" : "Service in the cluster";
    case "pathMode":
      return pathModes[value as FormValues["pathMode"]];
    case "externalTls":
      return value === "true" ? "On" : "Off";
    case "limitUnit":
      return `per ${value}`;
    default:
      return value;
  }
}

/**
 * The edits made from `base`, carried over to `theirs`: what was edited stays,
 * everything else follows the newer draft.
 */
export function rebase(
  base: FormValues,
  mine: FormValues,
  theirs: FormValues,
): FormValues {
  const result: Record<Field, string> = { ...theirs };
  for (const field of fields) {
    if (mine[field] !== base[field]) {
      result[field] = mine[field];
    }
  }
  // One choice in two fields: half of it over the other draft says neither.
  if (
    mine.pathMode !== base.pathMode ||
    mine.rewritePrefix !== base.rewritePrefix
  ) {
    result.pathMode = mine.pathMode;
    result.rewritePrefix = mine.rewritePrefix;
  }
  return result as FormValues;
}

const paths: Record<string, Field> = {
  address: "gateway",
  "address.gateway": "gateway",
  "address.gateway.namespace": "gateway",
  "address.gateway.name": "gateway",
  "address.host": "host",
  "address.pathPrefix": "pathPrefix",
  "backend.type": "backendType",
  "backend.service.namespace": "serviceNamespace",
  "backend.service.name": "serviceName",
  "backend.service.port": "servicePort",
  "backend.external.host": "externalHost",
  "backend.external.port": "externalPort",
  "backend.external.tls": "externalTls",
  protection: "protection",
  rateLimit: "limitRequests",
  "rateLimit.requests": "limitRequests",
  "rateLimit.unit": "limitUnit",
  cors: "corsOrigins",
  "cors.allowedOrigins": "corsOrigins",
  "cors.allowedMethods": "corsMethods",
  "cors.allowedHeaders": "corsHeaders",
  rewritePrefix: "rewritePrefix",
  timeoutSeconds: "timeoutSeconds",
};

/** The field of the form for a path inside the spec, as the backend names it. */
export function fieldOfPath(
  path: string | undefined,
  values: FormValues,
): Field | undefined {
  const inside = path?.replace(/^(spec\.)?(draft\.)?/, "");
  if (!inside) {
    return undefined;
  }
  const external = values.backendType === "external";
  if (["backend", "backend.service", "backend.external"].includes(inside)) {
    return external ? "externalHost" : "serviceName";
  }
  if (inside === "rewritePrefix" && values.pathMode !== "replace") {
    return "pathMode";
  }
  return Object.hasOwn(paths, inside) ? paths[inside] : undefined;
}
