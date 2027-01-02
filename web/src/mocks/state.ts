// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import { conflicts, deployBlockers } from "@/mocks/checks";
import { refreshEnvironments } from "@/mocks/promotion";
import { addAccessRequests, dana, omar } from "@/mocks/state.access";

/** The situations of the session that can be tried out. */
export const scenarios = [
  "editor",
  "read-only",
  /** Consumers with Keys in every state, one with none, and several Accesses. */
  "key-states",
  /** What to look at although it works: Backends, certificates, Keys. */
  "warnings",
  /** APIs in each state of an address change: preparing, verifying, failed. */
  "address-change",
  /** Dana, a Developer: the catalog, her applications with Keys, her requests. */
  "developer",
  /** Omar, an approver: requests of several people, one he cannot decide. */
  "approver",
  /** Staging and production: an API that is ahead, one still to promote. */
  "environments",
  "no-access",
  "signed-out",
  "unreachable",
] as const;
export type MockScenario = (typeof scenarios)[number];

/** What the mocked backend remembers, until the page is reloaded. */
export interface MockState {
  /** False once logged out: every operation asks for a session. */
  signedIn: boolean;
  /** False when requests get no answer at all. */
  reachable: boolean;
  me: Schemas["Me"];
  gateways: Schemas["Gateway"][];
  backendServices: Schemas["BackendService"][];
  apis: Schemas["Api"][];
  consumers: Schemas["Consumer"][];
  /** Access requests of everybody, newest first. */
  requests: Schemas["AccessRequest"][];
  /** The APIs the person sees by name; absent means all of them. */
  visibleApis?: string[];
  /** The APIs the person can update, so decide requests for; absent means all. */
  decidableApis?: string[];
  /** Keys that a Consumer with an owner may hold, unless it has its own limit. */
  keyLimit: number;
  /** Requests that one person may have pending. */
  maxPending: number;
  /** What Prometheus has to say about any deployed API. */
  traffic: Schemas["Traffic"]["state"];
  /** Whether calls can be recorded, where the Gateway can. */
  recordingEnabled: boolean;
  /** Whether the Gateway sends the copies while a call passes. */
  recordingCanStall: boolean;
  /** What was recorded, by API. */
  recordings: Record<string, MockRecording>;
  /** Newest first. */
  history: Schemas["HistoryEntry"][];
  /** Cached release notes returned by GET /releases. */
  releases: Schemas["Releases"];
}

export interface MockRecording {
  endedBecause?: Schemas["Recording"]["endedBecause"];
  active: boolean;
  startedAt: string;
  endsAt: string;
  calls: Schemas["RecordedCallDetail"][];
}

const gateway = { namespace: "gateways", name: "public" };

const paymentsSpec: Schemas["ApiSpec"] = {
  address: { gateway, host: "api.example.com", pathPrefix: "/payments" },
  backend: {
    type: "service",
    service: { namespace: "shop", name: "payments", port: 8080 },
  },
  protection: "protected",
};

function key(id: string, createdAt: string): Schemas["Key"] {
  return {
    id,
    prefix: `vk_${id}`,
    createdAt,
    createdBy: "oidc:operator@example.com",
    status: "active",
  };
}

function exposed(
  name: string,
  spec: Schemas["ApiSpec"],
  rest: Partial<Schemas["Api"]> = {},
): Schemas["Api"] {
  return {
    name,
    deployed: true,
    status: "ready",
    pendingChanges: false,
    address: spec.address,
    protection: spec.protection,
    ...(spec.backend && { backend: spec.backend }),
    ...(spec.rateLimit && { rateLimit: spec.rateLimit }),
    accessCount: rest.access?.length ?? 0,
    warnings: [],
    draft: spec,
    draftRevision: "1",
    deployedSpec: spec,
    url: `https://${spec.address?.host}${spec.address?.pathPrefix}`,
    access: [],
    deployBlockers: [],
    ...rest,
  };
}

/** A draft as it is right after its creation. */
export function newDraft(name: string): Schemas["Api"] {
  return {
    name,
    deployed: false,
    pendingChanges: false,
    protection: "protected",
    accessCount: 0,
    warnings: [],
    draft: { protection: "protected" },
    draftRevision: "1",
    access: [],
    deployBlockers: [
      {
        code: "incomplete",
        message: "The address is missing.",
        field: "address",
      },
      {
        code: "incomplete",
        message: "The backend is missing.",
        field: "backend",
      },
    ],
  };
}

/**
 * A draft asking for an address that a deployed API holds, with a backend in a
 * namespace that has not granted it yet.
 */
function conflicting(
  state: MockState,
  name: string,
  address: Schemas["Address"],
): Schemas["Api"] {
  const draft: Schemas["ApiSpec"] = {
    address,
    backend: {
      type: "service",
      service: { namespace: "analytics", name: "orders", port: 9000 },
    },
    protection: "protected",
  };
  return {
    ...newDraft(name),
    address,
    backend: draft.backend,
    draft,
    warnings: conflicts(state, name, draft),
    deployBlockers: deployBlockers(state, name, draft),
  };
}

function createMe(scenario: MockScenario): Schemas["Me"] {
  if (scenario === "no-access") {
    return {
      user: "oidc:guest@example.com",
      groups: ["oidc:staff"],
      canEnter: false,
      version: "0.4.1",
      level: "developer",
      actions: [],
    };
  }
  if (scenario === "read-only") {
    return {
      user: "oidc:viewer@example.com",
      groups: ["oidc:viewers"],
      canEnter: true,
      version: "0.4.1",
      level: "operator",
      actions: [],
    };
  }
  if (scenario === "developer") {
    return {
      user: dana,
      groups: ["oidc:developers"],
      canEnter: true,
      version: "0.4.1",
      level: "developer",
      actions: [],
    };
  }
  return {
    user: scenario === "approver" ? omar : "oidc:operator@example.com",
    groups: ["oidc:operators"],
    canEnter: true,
    version: "0.4.1",
    level: "operator",
    actions: [
      "apis.create",
      "apis.update",
      "apis.deploy",
      "apis.delete",
      "apis.manageAccess",
      "apis.addKey",
      "apis.test",
      "consumers.create",
      "consumers.update",
      "consumers.delete",
      "requests.decide",
      "keys.create",
      "keys.revoke",
    ],
  };
}

/** Consumers whose Keys are in each state the panel can show, and one with none. */
function keyStates(): Schemas["Consumer"][] {
  const at = (id: string, status: Schemas["Key"]["status"], note?: string) => ({
    ...key(id, "2026-11-20T08:30:00Z"),
    status,
    ...(note && { note }),
  });
  return [
    {
      name: "partner-acme",
      deleting: false,
      keys: [
        at("3pQx", "active", "Integration key"),
        at("9aLm", "revoking"),
        at("Zk4e", "waiting"),
      ],
      apis: [
        { apiName: "orders", status: "active" },
        { apiName: "catalog", status: "active" },
        { apiName: "weather", status: "waiting" },
      ],
    },
    {
      name: "mobile-app",
      deleting: false,
      keys: [at("c2Wq", "active"), at("Lp0d", "error", "iOS build")],
      apis: [
        { apiName: "orders", status: "active" },
        { apiName: "payments", status: "error" },
      ],
    },
    {
      name: "reporting-job",
      deleting: false,
      keys: [],
      apis: [{ apiName: "orders", status: "active" }],
    },
  ];
}

/** Three APIs that moved to another host, each at another point of the change. */
function addressChanges(): Schemas["Api"][] {
  const moved = (
    name: string,
    status: "waiting" | "error",
    reason: Schemas["Reason"],
    rest: Partial<Schemas["Api"]> = {},
  ) =>
    exposed(
      name,
      {
        address: {
          gateway,
          host: "partner.example.com",
          pathPrefix: `/${name}`,
        },
        backend: {
          type: "service",
          service: { namespace: "shop", name: "catalog", port: 80 },
        },
        protection: "protected",
      },
      {
        status,
        reason,
        previousAddress: {
          gateway,
          host: "api.example.com",
          pathPrefix: `/${name}`,
        },
        ...rest,
      },
    );
  return [
    moved("moving-prepare", "waiting", {
      code: "waitingForController",
      message:
        "Waiting for the Gateway to accept the HTTPRoute moving-prepare-b.",
      conditions: [
        {
          kind: "HTTPRoute",
          namespace: "varco",
          name: "moving-prepare-b",
          type: "Accepted",
          status: "Unknown",
          reason: "Pending",
          message: "Waiting for controller",
        },
      ],
    }),
    moved("moving-verify", "waiting", {
      code: "waitingForController",
      message:
        "The new address is prepared; the previous one is removed once it has settled.",
    }),
    moved("moving-failed", "error", {
      code: "addressConflict",
      message:
        "The HTTPRoute varco/theirs already holds partner.example.com/moving-failed.",
    }),
  ];
}

const day = 86_400_000;

/** APIs that work and still want a look, and Keys at each point of their life. */
function addWarnings(state: MockState) {
  const from = (days: number) =>
    new Date(Date.now() + days * day).toISOString();
  for (const api of state.apis) {
    if (api.deployed && api.address?.host === "api.example.com") {
      api.certificateExpiring = {
        host: "api.example.com",
        gateway,
        expiresAt: from(12),
        intermediate: false,
        secret: "api-example-com",
        secretNamespace: "varco",
      };
    }
    if (api.name === "orders") {
      api.backendDown = {
        namespace: "shop",
        service: "orders",
        port: 8080,
        since: from(-0.02),
        missing: false,
      };
    }
  }
  const at = (
    id: string,
    created: number,
    rest: Partial<Schemas["Key"]>,
  ): Schemas["Key"] => ({ ...key(id, from(created)), ...rest });
  state.consumers.push({
    name: "partner-acme",
    deleting: false,
    keys: [
      at("Ab12", -85, {
        expiresAt: from(5),
        expiringSoon: true,
        lastUsedOn: "2026-12-28",
        useKnownSince: "2026-12-01",
      }),
      at("Cd34", -40, {
        note: "Integration key",
        lastUsedOn: "2026-12-20",
        expiresAt: from(50),
        replacedBy: { id: "Ef56", prefix: "vk_Ef56", createdAt: from(-1) },
      }),
      at("Ef56", -1, {
        note: "Integration key",
        expiresAt: from(89),
        useKnownSince: "2026-12-01",
      }),
      at("Gh78", -120, { status: "expired", expiresAt: from(-30) }),
    ],
    apis: [{ apiName: "orders", status: "active" }],
  });
}

/** The Gateway of the examples is staging; another one is production. */
function addEnvironments(state: MockState) {
  state.me.environments = ["staging", "production"];
  const [staging, internal] = state.gateways;
  staging!.environment = "staging";
  internal!.environment = "staging";
  state.gateways.push({
    ...staging!,
    name: "production",
    environment: "production",
    hosts: [{ name: "live.example.com", protocol: "HTTPS" }],
  });
  const orders = state.apis.find(({ name }) => name === "orders")!;
  const live = key("9d0c", "2026-10-20T08:00:00Z");
  live.environment = "production";
  const shop = state.consumers.find(({ name }) => name === "web-shop")!;
  shop.keys[0]!.environment = "staging";
  shop.keys.push(live);
  state.apis.push(
    exposed(
      "orders-production",
      {
        ...orders.draft,
        address: {
          gateway: { namespace: "gateways", name: "production" },
          host: "live.example.com",
          pathPrefix: "/orders",
        },
        rateLimit: { requests: 20, unit: "second" },
      },
      {
        promotedFrom: {
          apiName: "orders",
          exists: true,
          deployed: true,
          differences: [],
        },
        accessCount: 1,
        access: [{ consumerName: "web-shop", status: "active", keys: [live] }],
      },
    ),
  );
  shop.apis.push({ apiName: "orders-production", status: "active" });
  for (const api of state.apis) {
    for (const access of api.access) {
      if (api.name !== "orders-production") {
        access.keys = access.keys.filter((item) => item !== live);
      }
    }
  }
}

/** Example data; a new copy on every call. */
export function createState(scenario: MockScenario = "editor"): MockState {
  const webShop = key("3fa9", "2026-10-02T09:12:00Z");
  const backOffice = key("77c1", "2026-09-14T15:40:00Z");

  const state: MockState = {
    signedIn: scenario !== "signed-out",
    reachable: scenario !== "unreachable",
    me: createMe(scenario),
    gateways: [
      {
        ...gateway,
        gatewayClass: "agentgateway",
        driver: "agentgateway",
        available: true,
        replicas: 4,
        hosts: [
          {
            name: "api.example.com",
            protocol: "HTTPS",
            certificateSecret: "api-example-com",
          },
          { name: "partner.example.com", protocol: "HTTPS" },
        ],
        capabilities: {
          protectedApis: true,
          externalBackends: true,
          rateLimitUnits: ["second", "minute"],
          rateLimitPerReplica: true,
          rateLimitShared: false,
          trafficMetrics: true,
          cors: true,
        },
      },
      // Only what the standard resources can do.
      {
        namespace: "gateways",
        name: "internal",
        gatewayClass: "plain",
        driver: "core",
        available: true,
        hosts: [{ name: "internal.example.com", protocol: "HTTP" }],
        capabilities: {
          protectedApis: false,
          externalBackends: false,
          rateLimitUnits: [],
          rateLimitPerReplica: false,
          rateLimitShared: false,
          trafficMetrics: false,
          cors: false,
        },
      },
    ],
    backendServices: [
      { namespace: "shop", name: "orders", ports: [{ port: 8080 }] },
      { namespace: "shop", name: "catalog", ports: [{ port: 80 }] },
    ],
    apis: [
      exposed(
        "orders",
        {
          address: { gateway, host: "api.example.com", pathPrefix: "/orders" },
          backend: {
            type: "service",
            service: { namespace: "shop", name: "orders", port: 8080 },
          },
          protection: "protected",
          rateLimit: { requests: 100, unit: "second" },
        },
        {
          accessCount: 2,
          access: [
            { consumerName: "web-shop", status: "active", keys: [webShop] },
            {
              consumerName: "back-office",
              status: "active",
              keys: [backOffice],
            },
          ],
        },
      ),
      exposed("catalog", {
        address: { gateway, host: "api.example.com", pathPrefix: "/catalog" },
        backend: {
          type: "service",
          service: { namespace: "shop", name: "catalog", port: 80 },
        },
        protection: "public",
      }),
      exposed("payments", paymentsSpec, {
        status: "error",
        reason: {
          code: "foreignPolicy",
          message:
            "A policy not created by Varco allows access without a key. The API does not answer.",
          conditions: [
            {
              kind: "AgentgatewayPolicy",
              namespace: "varco",
              name: "allow-debug",
              type: "Accepted",
              status: "True",
              reason: "Valid",
              message: "authorization.action: Permissive",
            },
          ],
        },
        pendingChanges: true,
        draft: {
          ...paymentsSpec,
          backend: {
            type: "service",
            service: { namespace: "shop", name: "payments", port: 9090 },
          },
          rateLimit: { requests: 600, unit: "minute" },
        },
        draftRevision: "2",
        accessCount: 1,
        access: [
          { consumerName: "web-shop", status: "error", keys: [webShop] },
        ],
      }),
      exposed(
        "weather",
        {
          address: {
            gateway,
            host: "api.example.com",
            pathPrefix: "/weather",
          },
          backend: {
            type: "external",
            external: { host: "weather.example.com", port: 443, tls: true },
          },
          protection: "protected",
        },
        {
          status: "waiting",
          previousAddress: {
            gateway,
            host: "api.example.com",
            pathPrefix: "/forecast",
          },
          reason: {
            code: "gatewayUnreachable",
            message: "The gateway has not answered the check without a key.",
          },
        },
      ),
      exposed(
        "legacy",
        {
          address: { gateway, host: "api.example.com", pathPrefix: "/legacy" },
          backend: {
            type: "service",
            service: { namespace: "shop", name: "legacy", port: 80 },
          },
          protection: "public",
        },
        { status: "deleting" },
      ),
      newDraft("reports"),
    ],
    consumers: [
      {
        name: "web-shop",
        deleting: false,
        keys: [webShop],
        apis: [
          { apiName: "orders", status: "active" },
          { apiName: "payments", status: "error" },
        ],
      },
      {
        name: "back-office",
        deleting: false,
        keys: [backOffice],
        apis: [{ apiName: "orders", status: "active" }],
      },
    ],
    requests: [],
    keyLimit: 5,
    maxPending: 10,
    traffic: "ok",
    recordingEnabled: true,
    recordingCanStall: false,
    recordings: {},
    history: [
      // Written before a change and never closed.
      {
        id: "5",
        time: "2026-11-28T10:20:00Z",
        actor: "oidc:operator@example.com",
        action: "api.delete",
        resourceType: "api",
        resourceName: "legacy",
        outcome: "failure",
        confirmed: false,
      },
      // A change that did not happen.
      {
        id: "4",
        time: "2026-11-28T10:15:00Z",
        actor: "oidc:operator@example.com",
        action: "api.deploy",
        resourceType: "api",
        resourceName: "orders-next",
        outcome: "failure",
        confirmed: true,
      },
      {
        id: "3",
        time: "2026-11-28T10:10:00Z",
        actor: "oidc:operator@example.com",
        action: "access.grant",
        resourceType: "api",
        resourceName: "orders",
        relatedName: "back-office",
        outcome: "success",
        confirmed: true,
      },
      {
        id: "2",
        time: "2026-11-28T10:05:00Z",
        actor: "oidc:operator@example.com",
        action: "api.deploy",
        resourceType: "api",
        resourceName: "orders",
        outcome: "success",
        confirmed: true,
      },
      {
        id: "1",
        time: "2026-11-28T10:00:00Z",
        actor: "oidc:operator@example.com",
        action: "session.login",
        resourceType: "session",
        outcome: "success",
        confirmed: true,
      },
    ],
    releases: {
      currentVersion: "0.4.1",
      enabled: true,
      stale: false,
      updatedAt: "2026-12-20T10:00:00Z",
      items: [
        {
          version: "0.4.1",
          title: "Varco 0.4.1",
          body: "## Changes\n- Improved update checks\n- Fixed key revocation order",
          url: "https://github.com/mattia33011/varcogateway/releases/tag/v0.4.1",
          publishedAt: "2026-12-01T10:00:00Z",
          prerelease: false,
        },
        {
          version: "0.4.0",
          title: "Varco 0.4.0",
          body: "Initial operator experience improvements with `varco` CLI notes.",
          url: "https://github.com/mattia33011/varcogateway/releases/tag/v0.4.0",
          publishedAt: "2026-11-15T10:00:00Z",
          prerelease: false,
        },
      ],
    },
  };
  if (scenario === "environments") {
    addEnvironments(state);
  }
  if (scenario === "warnings") {
    state.me.update = {
      version: "0.5.0",
      url: "https://github.com/mattia33011/varcogateway/releases/tag/v0.5.0",
    };
    state.releases.latestVersion = "0.5.0";
    state.releases.items.unshift({
      version: "0.5.0",
      title: "Varco 0.5.0",
      body: "## What's new\n- Added warnings for certificates and expiring keys\n- See [docs](https://github.com/mattia33011/varcogateway)",
      url: "https://github.com/mattia33011/varcogateway/releases/tag/v0.5.0",
      publishedAt: "2026-12-18T10:00:00Z",
      prerelease: false,
    });
    addWarnings(state);
  }
  if (scenario === "key-states") {
    state.consumers.push(...keyStates());
  }
  if (scenario === "developer" || scenario === "approver") {
    addAccessRequests(state, exposed);
  }
  if (scenario === "address-change") {
    state.apis.push(...addressChanges());
  }
  state.apis.push(
    conflicting(state, "orders-next", {
      gateway,
      host: "api.example.com",
      pathPrefix: "/orders",
    }),
  );
  refreshEnvironments(state);
  return state;
}
