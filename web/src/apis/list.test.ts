// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import type { Schemas } from "@/api/client";
import {
  bucketOf,
  formatAddress,
  formatBackend,
  formatRateLimit,
  isStopped,
  lookOf,
  needsYou,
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
  it("keeps everything without a search", () => {
    expect(names(apis, "")).toHaveLength(apis.length);
  });

  it("puts first what is wrong, waiting or not known, not what is going away", () => {
    expect(apis.filter(needsYou).map(({ name }) => name)).toEqual([
      "payments",
      "weather",
    ]);
    expect(needsYou(api("a", { status: undefined }))).toBe(true);
  });

  it("puts first a draft that something is in the way of", () => {
    const draft = { deployed: false, status: undefined };
    const warnings = [{ code: "addressConflict" as const, message: "Taken." }];
    expect(needsYou(api("a", draft))).toBe(false);
    expect(needsYou(api("a", { ...draft, warnings }))).toBe(true);
    expect(needsYou(api("a", { warnings }))).toBe(false);
  });

  it.each(["ORD", "example.com", "/shop", "api.example.com/sh", " orders "])(
    "searches names and addresses for %j",
    (search) => expect(names(apis, search)).toEqual(["orders"]),
  );

  it("searches the word of the state, as it is shown", () => {
    expect(names(apis, "error")).toEqual(["payments"]);
    expect(names(apis, "ready")).toEqual(["orders"]);
    expect(names(apis, "ready", true)).toEqual([]);
  });

  it.each([
    [{}, "ready", "Ready"],
    [{ protection: "public" }, "public", "Public"],
    [{ status: "waiting" }, "waiting", "Waiting"],
    [
      { status: "waiting", previousAddress: { host: "a.example.com" } },
      "waiting",
      "Moving",
    ],
    [{ status: "error" }, "error", "Error"],
    [
      { status: "error", reason: { code: "probeFailed", message: "" } },
      "error",
      "Stopped",
    ],
    [{ status: undefined }, "draft", "Unknown"],
    [{ deployed: false, status: undefined }, "draft", "Draft"],
  ] as const)("draws and says %o", (rest, gate, word) => {
    expect(lookOf(api("a", rest), false)).toEqual({ gate, word });
  });

  it("does not repeat a success from an old answer, but keeps a failure", () => {
    expect(lookOf(api("a"), true).word).toBe("Unknown");
    expect(lookOf(api("a", { protection: "public" }), true).word).toBe(
      "Unknown",
    );
    expect(lookOf(api("a", { status: "error" }), true).word).toBe("Error");
  });

  it("calls stopped only an API that Varco closed, and that nothing answers for", () => {
    const reason = { code: "foreignPolicy" as const, message: "" };
    expect(isStopped(api("a", { status: "error", reason }))).toBe(true);
    expect(
      isStopped(
        api("a", {
          status: "error",
          reason,
          previousAddress: { host: "a.example.com" },
        }),
      ),
    ).toBe(false);
    expect(
      isStopped(
        api("a", {
          status: "error",
          reason: { code: "certificateInvalid", message: "" },
        }),
      ),
    ).toBe(false);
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
});
