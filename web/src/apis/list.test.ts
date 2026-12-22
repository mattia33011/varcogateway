// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import type { Schemas } from "@/api/client";
import {
  bucketOf,
  countByFilter,
  formatAddress,
  formatBackend,
  formatRateLimit,
  parseFilter,
  selectApis,
  stateOf,
} from "@/apis/list";

function api(
  name: string,
  rest: Partial<Schemas["ApiSummary"]> = {},
): Schemas["ApiSummary"] {
  return {
    name,
    deployed: true,
    status: "ready",
    pendingChanges: false,
    protection: "protected",
    accessCount: 0,
    warnings: [],
    ...rest,
  };
}

const apis = [
  api("orders", { address: { host: "api.example.com", pathPrefix: "/shop" } }),
  api("payments", { status: "error" }),
  api("weather", { status: "waiting" }),
  api("legacy", { status: "deleting" }),
  // Withdrawn, but still answering.
  api("catalog", { deployed: false, status: "withdrawing" }),
  api("reports", { deployed: false, status: undefined }),
];

const names = (...args: Parameters<typeof selectApis>) =>
  selectApis(...args).map((item) => item.name);

describe("API list", () => {
  it("keeps everything without search and filter", () => {
    expect(names(apis, "all", "")).toHaveLength(apis.length);
  });

  it("needs attention when there is a status other than ready", () => {
    expect(names(apis, "attention", "")).toEqual([
      "payments",
      "weather",
      "legacy",
      "catalog",
    ]);
  });

  it("counts as draft whatever is not deployed", () => {
    expect(names(apis, "draft", "")).toEqual(["catalog", "reports"]);
  });

  it.each(["ORD", "example.com", "/shop", "api.example.com/sh", " orders "])(
    "searches names and addresses for %j",
    (search) => expect(names(apis, "all", search)).toEqual(["orders"]),
  );

  it("applies search and filter together", () => {
    expect(names(apis, "draft", "orders")).toEqual([]);
    expect(names(apis, "attention", "pay")).toEqual(["payments"]);
  });

  it.each([
    [api("a"), "ready"],
    [api("a", { status: "error" }), "error"],
    [api("a", { deployed: false, status: "withdrawing" }), "withdrawing"],
    [api("a", { deployed: false, status: undefined }), "draft"],
    // Never taken for a success.
    [api("a", { status: undefined }), "unknown"],
  ])("tells the state of %o", (item, state) => {
    expect(stateOf(item)).toBe(state);
  });

  it.each([
    [undefined, undefined],
    [{}, undefined],
    [{ host: "api.example.com" }, "api.example.com/…"],
    [{ pathPrefix: "/orders" }, "…/orders"],
    [
      { host: "api.example.com", pathPrefix: "/orders" },
      "api.example.com/orders",
    ],
  ])("writes the address %o", (address, text) => {
    expect(formatAddress(address)).toBe(text);
  });

  it("keeps the links of the older Drafts filter", () => {
    expect(parseFilter("drafts")).toBe("draft");
  });

  it("puts every API in one group, with what is not known among those waiting", () => {
    expect(apis.map(bucketOf)).toEqual([
      "ready",
      "error",
      "waiting",
      "waiting",
      "waiting",
      "draft",
    ]);
    expect(bucketOf(api("a", { status: undefined }))).toBe("waiting");
  });

  it("counts what each pill shows", () => {
    expect(countByFilter(apis)).toEqual({
      all: 6,
      ready: 1,
      waiting: 3,
      error: 1,
      draft: 2,
      attention: 4,
    });
    expect(countByFilter([])).toMatchObject({ all: 0, attention: 0 });
  });

  it.each([
    [undefined, undefined],
    [{ requests: 100, unit: "second" }, "100 / s"],
    [{ requests: 600, unit: "minute" }, "600 / min"],
  ] as const)("writes the rate limit %o", (limit, text) => {
    expect(formatRateLimit(limit)).toBe(text);
  });

  it.each([
    [undefined, undefined],
    [{ type: "service" }, undefined],
    [
      {
        type: "service",
        service: { namespace: "shop", name: "orders", port: 8080 },
      },
      "shop/orders:8080",
    ],
    [{ type: "service", service: { name: "orders", port: 80 } }, "orders:80"],
    [
      {
        type: "external",
        external: { host: "weather.example.com", port: 443, tls: true },
      },
      "weather.example.com:443",
    ],
  ] as const)("writes the backend %o", (backend, text) => {
    expect(formatBackend(backend as Parameters<typeof formatBackend>[0])).toBe(
      text,
    );
  });

  it("falls back to every API for an unknown filter", () => {
    expect(parseFilter("drafts")).toBe("draft");
    expect(parseFilter("nope")).toBe("all");
    expect(parseFilter(null)).toBe("all");
  });
});
