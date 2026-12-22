// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { MockState } from "@/mocks/state";

type Api = Schemas["Api"];
type Consumer = Schemas["Consumer"];
type Key = Schemas["DeveloperKey"];
type AccessRequest = Schemas["AccessRequest"];
type Exposed = (
  name: string,
  spec: Schemas["ApiSpec"],
  rest?: Partial<Api>,
) => Api;

const gateway = { namespace: "gateways", name: "public" };
const hour = 3_600_000;
const day = 24 * hour;

export const dana = "oidc:dana@example.com";
export const omar = "oidc:omar@example.com";

const protectedApi = (
  exposed: Exposed,
  name: string,
  rest: Partial<Api> = {},
) =>
  exposed(
    name,
    {
      address: { gateway, host: "api.example.com", pathPrefix: `/${name}` },
      backend: {
        type: "service",
        service: { namespace: "shop", name, port: 8080 },
      },
      protection: "protected",
    },
    rest,
  );

/**
 * What the screens of a Developer and of an approver need: APIs a Developer
 * sees or not, requests of several people in each state, and applications of
 * Dana with Keys in each state. The approver is Omar, who decides every API but
 * `notifications`.
 *
 * Fake `vk_` prefixes only: no value of a Key exists in the state.
 */
export function addAccessRequests(state: MockState, exposed: Exposed) {
  const now = Date.now();
  const ago = (ms: number) => new Date(now - ms).toISOString();

  state.apis.push(
    protectedApi(exposed, "inventory"),
    protectedApi(exposed, "shipping"),
    protectedApi(exposed, "notifications"),
  );
  // The Developer sees these by name: not weather, drafts or the rest.
  state.visibleApis = [
    "orders",
    "catalog",
    "payments",
    "inventory",
    "shipping",
    "notifications",
    "legacy",
  ];
  state.decidableApis = [
    "orders",
    "catalog",
    "payments",
    "weather",
    "inventory",
    "shipping",
  ];

  const key = (
    id: string,
    prefix: string,
    status: Key["status"],
    created: number,
    note?: string,
  ): Key => ({
    id,
    prefix,
    status,
    createdAt: ago(created),
    ...(note && { note }),
  });
  const owned = (
    name: string,
    owner: string | undefined,
    keys: Key[],
    maxKeys?: number,
  ): Consumer => ({
    name,
    deleting: false,
    keys: keys.map((item) => ({ ...item, createdBy: owner ?? omar })),
    apis: [],
    ...(owner && { owner }),
    ...(maxKeys && { maxKeys }),
  });
  const consumers = [
    // Three Keys, one of them being revoked and one still waiting.
    owned("checkout-web", dana, [
      key("k1", "vk_8f3aQ", "active", 40 * day, "Production"),
      key("k2", "vk_c91dX", "waiting", 20_000),
      key("k3", "vk_02beZ", "revoking", 2 * hour),
    ]),
    // At the limit of 5: a new Key is refused until one is revoked.
    owned("mobile-app", dana, [
      key("k4", "vk_71aaB", "active", 90 * day),
      key("k5", "vk_44c0M", "active", 60 * day),
      key("k6", "vk_e2d9T", "active", 30 * day),
      key("k7", "vk_9b10R", "active", 12 * day),
      key("k8", "vk_5f6eN", "error", 1 * day, "iOS build"),
    ]),
    // Approved, and no Key yet.
    owned("partner-sync", dana, []),
    owned("billing-portal", "oidc:lena@example.com", [
      key("k9", "vk_a7e1C", "active", 5 * day),
    ]),
    // Made by an Operator: no owner, so no limit.
    owned("internal-batch", undefined, [
      key("k10", "vk_3c3cD", "active", 200 * day),
    ]),
  ];
  state.consumers.push(...consumers);

  const access = (apiName: string, consumer: string) => {
    const api = state.apis.find(({ name }) => name === apiName)!;
    const holder = consumers.find(({ name }) => name === consumer)!;
    api.access.push({
      consumerName: consumer,
      status: "active",
      keys: holder.keys,
    });
    api.accessCount = api.access.length;
    holder.apis.push({ apiName, status: "active" });
  };
  access("inventory", "checkout-web");
  access("orders", "mobile-app");
  access("inventory", "partner-sync");
  access("payments", "billing-portal");

  let sequence = 0;
  const request = (
    apiName: string,
    application: string,
    requester: string,
    state_: AccessRequest["state"],
    created: number,
    rest: Partial<AccessRequest> = {},
  ): AccessRequest => ({
    id: `req-${String(++sequence).padStart(4, "0")}`,
    apiName,
    application,
    requester,
    state: state_,
    createdAt: ago(created),
    ...rest,
  });
  const decided = (decidedAgo: number, reason?: string) => ({
    decidedAt: ago(decidedAgo),
    decidedBy: omar,
    ...(reason && { decisionReason: reason }),
  });
  const lena = "oidc:lena@example.com";
  const tom = "oidc:tom@example.com";
  state.requests.push(
    // Newest first.
    request(
      "inventory",
      "stock-sync",
      "oidc:sara@example.com",
      "pending",
      40 * 60_000,
    ),
    request("orders", "checkout-web", dana, "pending", 3 * hour, {
      reason: "Create orders from the cart.",
    }),
    request(
      "orders",
      "ops-dashboard",
      "oidc:marco@example.com",
      "pending",
      5 * hour,
      {
        reason:
          "Read-only dashboard for the support team, about 2 requests a second.",
      },
    ),
    // Asked again after a rejection: the approver sees how the first ended.
    request("shipping", "label-printer", tom, "pending", 20 * hour, {
      reason: "The warehouse application cannot print labels.",
      previousOutcome: {
        state: "rejected",
        decisionReason: "Use the warehouse application instead.",
        decidedAt: ago(11 * day),
      },
    }),
    request("payments", "billing-portal", lena, "pending", 26 * hour, {
      reason: "Invoices page needs to read payments.",
    }),
    // The approver cannot decide this API.
    request(
      "notifications",
      "alerts-bot",
      "oidc:ines@example.com",
      "pending",
      2 * hour,
      {
        reason: "Send alerts.",
      },
    ),
    request("inventory", "partner-sync", dana, "approved", 2 * day, {
      reason: "Nightly stock export to the partner.",
      ...decided(20 * hour),
    }),
    request("shipping", "partner-sync", dana, "rejected", 6 * day, {
      reason: "Tracking links.",
      ...decided(
        5 * day,
        "Shipping is internal for now. Ask again after the partner contract is signed.",
      ),
    }),
    request(
      "payments",
      "billing-portal",
      lena,
      "approved",
      8 * day,
      decided(7 * day),
    ),
    request("payments", "checkout-web", dana, "withdrawn", 9 * day, {
      reason: "Wrong API.",
      decidedAt: ago(9 * day - hour),
      decidedBy: dana,
    }),
    request("shipping", "label-printer", tom, "rejected", 12 * day, {
      reason: "Print labels.",
      ...decided(11 * day, "Use the warehouse application instead."),
    }),
    // Closed because its API went away.
    request("legacy", "partner-sync", dana, "rejected", 30 * day, {
      ...decided(29 * day, "API no longer available"),
      statusReason: {
        code: "apiUnavailable",
        message: "The API was withdrawn: the request was closed.",
      },
    }),
    // A receipt: its application was deleted by an Operator.
    request("orders", "old-batch", dana, "approved", 60 * day, {
      ...decided(59 * day),
      applicationRemoved: true,
    }),
    request("inventory", "checkout-web", dana, "approved", 41 * day, {
      reason: "Show stock on the product page.",
      ...decided(40 * day),
    }),
    request(
      "orders",
      "mobile-app",
      dana,
      "approved",
      91 * day,
      decided(90 * day),
    ),
  );
}
