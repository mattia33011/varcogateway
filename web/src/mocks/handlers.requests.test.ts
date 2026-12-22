// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { api, body } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { server } from "@/test/server";

function mock(scenario: MockScenario, settleAfter = 0) {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter }));
  return state;
}

const catalog = async () => body(await api.GET("/catalog")).items;
const requests = async (state?: "pending" | "approved") =>
  body(await api.GET("/requests", { params: { query: { state } } }));
const ask = (apiName: string, application: string, reason?: string) =>
  api.POST("/requests", { body: { apiName, application, reason } });
const act = (verb: "withdraw" | "approve" | "reject", requestId: string) =>
  api.POST(`/requests/{requestId}/${verb}`, {
    params: { path: { requestId } },
  });
const applications = async () => body(await api.GET("/me/applications")).items;
const createKey = (consumerName: string) =>
  api.POST("/consumers/{consumerName}/keys", {
    params: { path: { consumerName } },
    body: {},
  });
const rejection = (status: number, code: string) => ({
  status,
  problem: { code },
});

describe("mocked session level", () => {
  it("tells operators from developers", async () => {
    mock("editor");
    expect(body(await api.GET("/me"))).toMatchObject({ level: "operator" });
    mock("developer");
    expect(body(await api.GET("/me"))).toMatchObject({
      level: "developer",
      canEnter: true,
      actions: [],
    });
  });

  it("gives a Developer nothing of the Operators", async () => {
    mock("developer");
    await expect(api.GET("/apis")).rejects.toMatchObject({ status: 403 });
    await expect(api.GET("/consumers")).rejects.toMatchObject({ status: 403 });
    await expect(api.GET("/history")).rejects.toMatchObject({ status: 403 });
  });
});

describe("mocked catalog", () => {
  it("lists what the Developer sees, without the Backend", async () => {
    mock("developer");
    const items = await catalog();
    const names = items.map(({ name }) => name);
    expect(names).toEqual(
      expect.arrayContaining(["orders", "catalog", "inventory", "legacy"]),
    );
    // Not seen by name, a draft and an API that is not deployed.
    expect(names).not.toContain("weather");
    expect(names).not.toContain("reports");
    expect(JSON.stringify(items)).not.toMatch(/backend|gateway|draft/i);
  });

  it("says why an API takes no request", async () => {
    mock("developer");
    const items = await catalog();
    expect(items.find(({ name }) => name === "catalog")).toMatchObject({
      protection: "public",
      requestable: false,
      notRequestable: { code: "apiPublic" },
    });
    expect(items.find(({ name }) => name === "legacy")).toMatchObject({
      requestable: false,
      notRequestable: { code: "apiRetiring" },
    });
    expect(items.find(({ name }) => name === "orders")).toMatchObject({
      requestable: true,
      rateLimit: { requests: 100, unit: "second" },
    });
  });

  it("gives the state per application, not per API", async () => {
    mock("developer");
    const orders = (await catalog()).find(({ name }) => name === "orders")!;
    expect(orders.applications).toMatchObject([
      { application: "checkout-web", state: "pending" },
      { application: "mobile-app", state: "granted" },
    ]);
    const shipping = (await catalog()).find(({ name }) => name === "shipping")!;
    expect(shipping.applications).toMatchObject([
      {
        application: "partner-sync",
        state: "rejected",
        decisionReason:
          "Shipping is internal for now. Ask again after the partner contract is signed.",
      },
    ]);
    const one = body(
      await api.GET("/catalog/{apiName}", {
        params: { path: { apiName: "inventory" } },
      }),
    );
    expect(one.applications.map(({ state }) => state)).toEqual([
      "granted",
      "granted",
    ]);
  });

  it("does not know an API that is not seen", async () => {
    mock("developer");
    for (const apiName of ["weather", "reports", "nothing"]) {
      await expect(
        api.GET("/catalog/{apiName}", { params: { path: { apiName } } }),
      ).rejects.toMatchObject({ status: 404 });
    }
  });
});

describe("mocked requests of a Developer", () => {
  it("lists only her own, with the state filter", async () => {
    mock("developer");
    const all = await requests();
    expect(all.undecidable).toBe(0);
    expect(all.items.every(({ requester }) => requester.includes("dana"))).toBe(
      true,
    );
    const states = new Set(all.items.map(({ state }) => state));
    expect(states).toEqual(
      new Set(["pending", "approved", "rejected", "withdrawn"]),
    );
    expect((await requests("pending")).items).toHaveLength(1);
  });

  it("asks, and refuses every case on its own code", async () => {
    mock("developer");
    const made = body(await ask("inventory", "analytics", "Reports."));
    expect(made).toMatchObject({
      apiName: "inventory",
      application: "analytics",
      state: "pending",
      requester: "oidc:dana@example.com",
    });
    await expect(ask("inventory", "analytics")).rejects.toMatchObject(
      rejection(409, "duplicateRequest"),
    );
    await expect(ask("inventory", "billing-portal")).rejects.toMatchObject(
      rejection(409, "nameInUse"),
    );
    // Held by an Operator, and by the pending request of another person.
    await expect(ask("inventory", "internal-batch")).rejects.toMatchObject(
      rejection(409, "nameInUse"),
    );
    await expect(ask("inventory", "stock-sync")).rejects.toMatchObject(
      rejection(409, "nameInUse"),
    );
    await expect(ask("catalog", "analytics-2")).rejects.toMatchObject(
      rejection(409, "apiNotRequestable"),
    );
    await expect(ask("legacy", "analytics-2")).rejects.toMatchObject(
      rejection(409, "apiNotRequestable"),
    );
    await expect(ask("weather", "analytics-2")).rejects.toMatchObject({
      status: 404,
    });
    await expect(ask("inventory", "Bad_Name")).rejects.toMatchObject({
      status: 422,
    });
    await expect(
      ask("inventory", "analytics-2", "x".repeat(501)),
    ).rejects.toMatchObject({ status: 422 });
  });

  it("stops at ten pending requests", async () => {
    mock("developer");
    for (let i = 0; i < 9; i++) {
      await ask("inventory", `app-${i}`);
    }
    await expect(ask("inventory", "one-more")).rejects.toMatchObject(
      rejection(409, "requestLimitReached"),
    );
  });

  it("shows the previous outcome of the same API and application", async () => {
    mock("developer");
    const again = body(await ask("shipping", "partner-sync"));
    expect(again.previousOutcome).toMatchObject({
      state: "rejected",
      decisionReason:
        "Shipping is internal for now. Ask again after the partner contract is signed.",
    });
  });

  it("withdraws its own pending request, once", async () => {
    mock("developer", 60_000);
    const pending = (await requests("pending")).items[0]!;
    const answer = body(await act("withdraw", pending.id));
    // Still what the controller confirmed.
    expect(answer.state).toBe("pending");
    await expect(act("withdraw", pending.id)).rejects.toMatchObject(
      rejection(409, "alreadyDecided"),
    );
  });

  it("settles a withdrawal", async () => {
    mock("developer");
    const pending = (await requests("pending")).items[0]!;
    await act("withdraw", pending.id);
    const after = (await requests()).items.find(({ id }) => id === pending.id);
    expect(after).toMatchObject({ state: "withdrawn" });
    await expect(act("withdraw", pending.id)).rejects.toMatchObject(
      rejection(409, "alreadyDecided"),
    );
  });

  it("does not let her touch or decide what is not hers", async () => {
    const state = mock("developer");
    const others = state.requests.find(({ requester }) =>
      requester.includes("lena"),
    )!;
    await expect(act("withdraw", others.id)).rejects.toMatchObject(
      rejection(403, "notOwner"),
    );
    await expect(act("approve", others.id)).rejects.toMatchObject({
      status: 403,
    });
    await expect(act("withdraw", "req-none")).rejects.toMatchObject({
      status: 404,
    });
  });
});

describe("mocked applications and Keys of a Developer", () => {
  it("lists her applications with Keys in each state, never a value", async () => {
    mock("developer");
    const items = await applications();
    expect(items.map(({ name }) => name)).toEqual([
      "checkout-web",
      "mobile-app",
      "partner-sync",
    ]);
    const checkout = items[0]!;
    expect(checkout.keys.map(({ status }) => status)).toEqual([
      "active",
      "waiting",
      "revoking",
    ]);
    // The Key being revoked does not count.
    expect(checkout).toMatchObject({ keyCount: 2, keyLimit: 5 });
    expect(checkout.accesses).toEqual([
      { apiName: "inventory", status: "active" },
    ]);
    expect(items[1]).toMatchObject({ keyCount: 5 });
    expect(items[2]).toMatchObject({ keyCount: 0, keys: [] });
    expect(JSON.stringify(items)).not.toMatch(/value|createdBy/);
  });

  it("creates a Key with its value shown once, up to the limit", async () => {
    mock("developer");
    const made = (await createKey("checkout-web")).data!;
    expect(made.value).toMatch(/^vk_[A-Z0-9]{64}$/);
    expect(JSON.stringify(await applications())).not.toContain(made.value);
    await createKey("checkout-web");
    await createKey("checkout-web");
    await expect(createKey("checkout-web")).rejects.toMatchObject(
      rejection(409, "keyLimitReached"),
    );
    await expect(createKey("mobile-app")).rejects.toMatchObject(
      rejection(409, "keyLimitReached"),
    );
  });

  it("makes the new Key before the old one goes", async () => {
    mock("developer");
    await api.DELETE("/consumers/{consumerName}/keys/{keyId}", {
      params: { path: { consumerName: "mobile-app", keyId: "k8" } },
    });
    // k8 is revoking: it no longer counts.
    await expect(createKey("mobile-app")).resolves.toMatchObject({
      response: { status: 201 },
    });
  });

  it("keeps her out of the applications of others", async () => {
    mock("developer");
    await expect(createKey("billing-portal")).rejects.toMatchObject(
      rejection(403, "notOwner"),
    );
    await expect(
      api.DELETE("/consumers/{consumerName}/keys/{keyId}", {
        params: { path: { consumerName: "billing-portal", keyId: "k9" } },
      }),
    ).rejects.toMatchObject(rejection(403, "notOwner"));
    await expect(createKey("nothing")).rejects.toMatchObject({ status: 404 });
  });
});

describe("mocked approver", () => {
  it("sees what he can decide and counts what he cannot", async () => {
    mock("approver");
    const all = await requests();
    expect(all.items.map(({ apiName }) => apiName)).not.toContain(
      "notifications",
    );
    // The alerts of `notifications` and the closed one of `legacy`.
    expect(all.undecidable).toBe(2);
    const pending = await requests("pending");
    expect(pending.items).toHaveLength(5);
    expect(pending.undecidable).toBe(1);
    expect(
      pending.items.find(({ application }) => application === "label-printer")
        ?.previousOutcome,
    ).toMatchObject({ state: "rejected" });
  });

  it("approves: the owner is the requester, and no Key is made", async () => {
    const state = mock("approver");
    const stock = state.requests.find(
      ({ application }) => application === "stock-sync",
    )!;
    const answer = body(await act("approve", stock.id));
    expect(answer.state).toBe("pending");
    expect(
      (await requests()).items.find(({ id }) => id === stock.id),
    ).toMatchObject({
      state: "approved",
      decidedBy: "oidc:omar@example.com",
    });
    const consumer = body(
      await api.GET("/consumers/{consumerName}", {
        params: { path: { consumerName: "stock-sync" } },
      }),
    );
    expect(consumer).toMatchObject({
      owner: "oidc:sara@example.com",
      keys: [],
      apis: [{ apiName: "inventory" }],
    });
  });

  it("rejects with a reason, and decides only once", async () => {
    mock("approver", 60_000);
    const first = (await requests("pending")).items[0]!;
    await api.POST("/requests/{requestId}/reject", {
      params: { path: { requestId: first.id } },
      body: { reason: "Not now." },
    });
    await expect(act("approve", first.id)).rejects.toMatchObject(
      rejection(409, "alreadyDecided"),
    );
    await expect(
      api.POST("/requests/{requestId}/reject", {
        params: { path: { requestId: first.id } },
        body: { reason: "x".repeat(501) },
      }),
    ).rejects.toMatchObject({ status: 422 });
  });

  it("cannot decide an API he cannot update", async () => {
    const state = mock("approver");
    const alerts = state.requests.find(
      ({ application }) => application === "alerts-bot",
    )!;
    await expect(act("approve", alerts.id)).rejects.toMatchObject({
      status: 403,
    });
    await expect(act("approve", "req-none")).rejects.toMatchObject({
      status: 404,
    });
  });

  it("refuses an approval whose name was taken meanwhile", async () => {
    const state = mock("approver");
    const stock = state.requests.find(
      ({ application }) => application === "stock-sync",
    )!;
    state.consumers.push({
      name: "stock-sync",
      deleting: false,
      keys: [],
      apis: [],
      owner: "oidc:someone@example.com",
    });
    await expect(act("approve", stock.id)).rejects.toMatchObject(
      rejection(409, "nameInUse"),
    );
  });

  it("is not a Developer: no applications, no request of his own", async () => {
    mock("approver");
    expect(await applications()).toEqual([]);
    await expect(ask("inventory", "mine")).rejects.toMatchObject({
      status: 403,
    });
  });

  it("keeps a request closed because its API went away", async () => {
    mock("approver");
    const closed = (await requests()).items.find(
      ({ statusReason }) => statusReason?.code === "apiUnavailable",
    );
    // Its API is no longer decidable, so it only shows to the Developer.
    expect(closed).toBeUndefined();
    mock("developer");
    expect(
      (await requests()).items.find(
        ({ statusReason }) => statusReason?.code === "apiUnavailable",
      ),
    ).toMatchObject({ state: "rejected" });
  });
});

describe("mocked consumer update", () => {
  it("sets and takes away the owner and the Key limit", async () => {
    mock("approver");
    const patch = (value: { owner?: string | null; maxKeys?: number | null }) =>
      api.PATCH("/consumers/{consumerName}", {
        params: { path: { consumerName: "internal-batch" } },
        body: value,
      });
    expect(
      body(await patch({ owner: "oidc:dana@example.com", maxKeys: 8 })),
    ).toMatchObject({ owner: "oidc:dana@example.com", maxKeys: 8 });
    const cleared = body(await patch({ owner: null, maxKeys: null }));
    expect(cleared.owner).toBeUndefined();
    expect(cleared.maxKeys).toBeUndefined();
    await expect(patch({ owner: "dana" })).rejects.toMatchObject({
      status: 422,
    });
    await expect(patch({ maxKeys: 0 })).rejects.toMatchObject({ status: 422 });
    await expect(
      api.PATCH("/consumers/{consumerName}", {
        params: { path: { consumerName: "nothing" } },
        body: {},
      }),
    ).rejects.toMatchObject({ status: 404 });
  });

  it("is for Operators who may", async () => {
    mock("read-only");
    await expect(
      api.PATCH("/consumers/{consumerName}", {
        params: { path: { consumerName: "web-shop" } },
        body: { maxKeys: 3 },
      }),
    ).rejects.toMatchObject({ status: 403 });
  });
});
