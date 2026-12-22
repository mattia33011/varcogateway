// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { api, body } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { server } from "@/test/server";

function mock(scenario: MockScenario = "editor", settleAfter = 0) {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter }));
  return state;
}

const path = (apiName: string, consumerName?: string) => ({
  params: { path: { apiName, consumerName: consumerName! } },
});
const read = async (name: string) =>
  body(await api.GET("/apis/{apiName}", path(name)));
const consumer = async (consumerName: string) =>
  body(await api.GET("/consumers/{consumerName}", path("", consumerName)));
const grant = (apiName: string, consumerName: string) =>
  api.PUT("/apis/{apiName}/access/{consumerName}", path(apiName, consumerName));
const remove = (apiName: string, consumerName: string) =>
  api.DELETE(
    "/apis/{apiName}/access/{consumerName}",
    path(apiName, consumerName),
  );
const addKey = (apiName: string, name: string) =>
  api.POST("/apis/{apiName}/keys", { ...path(apiName), body: { name } });
const createKey = (consumerName: string, note?: string) =>
  api.POST("/consumers/{consumerName}/keys", {
    params: { path: { consumerName } },
    body: { note },
  });
const revoke = (consumerName: string, keyId: string) =>
  api.DELETE("/consumers/{consumerName}/keys/{keyId}", {
    params: { path: { consumerName, keyId } },
  });

describe("mocked access", () => {
  it("adds a key: consumer, key and access in one step, shown once", async () => {
    mock("editor", 60_000);
    const { data, response } = await addKey("orders", "mobile-app");
    expect(response.status).toBe(201);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(data!.value).toMatch(/^vk_[A-Z0-9]{64}$/);
    expect(data).toMatchObject({
      consumerName: "mobile-app",
      key: { status: "waiting", createdBy: "oidc:operator@example.com" },
    });
    expect(data!.value.startsWith(data!.key.prefix)).toBe(true);

    const seen = (await read("orders")).access.find(
      ({ consumerName }) => consumerName === "mobile-app",
    );
    expect(seen).toMatchObject({
      status: "waiting",
      reason: { code: "waitingForController" },
      keys: [{ id: data!.key.id }],
    });
    // Nothing reads the value again.
    expect(JSON.stringify(await read("orders"))).not.toContain(data!.value);
    expect(JSON.stringify(await consumer("mobile-app"))).not.toContain(
      data!.value,
    );
  });

  it("settles a new access and its key", async () => {
    mock();
    await addKey("orders", "mobile-app");
    expect(await consumer("mobile-app")).toMatchObject({
      keys: [{ status: "active" }],
      apis: [{ apiName: "orders", status: "active" }],
    });
    expect(
      (await read("orders")).access.find(
        (a) => a.consumerName === "mobile-app",
      ),
    ).toMatchObject({ status: "active" });
    expect((await read("orders")).accessCount).toBe(3);
  });

  it("waits for the first deploy of a draft", async () => {
    mock();
    await addKey("reports", "mobile-app");
    expect((await read("reports")).access).toMatchObject([
      { status: "waiting", reason: { code: "notDeployed" } },
    ]);
  });

  it("refuses a taken or invalid name, or a missing API", async () => {
    mock();
    await expect(addKey("orders", "web-shop")).rejects.toMatchObject({
      status: 409,
      problem: { code: "nameTaken" },
    });
    await expect(addKey("orders", "Not Valid")).rejects.toMatchObject({
      status: 422,
      problem: { errors: [{ field: "name" }] },
    });
    await expect(addKey("missing", "mobile-app")).rejects.toMatchObject({
      status: 404,
    });
    await expect(addKey("legacy", "mobile-app")).rejects.toMatchObject({
      status: 409,
      problem: { code: "resourceDeleting" },
    });
    expect(
      await api.GET("/consumers").then(({ data }) => data!.items),
    ).toHaveLength(2);
  });

  it("refuses a name that an access still refers to", async () => {
    const state = mock();
    state.consumers.pop();
    await expect(addKey("orders", "back-office")).rejects.toMatchObject({
      status: 409,
      problem: { code: "nameTaken" },
    });
  });

  it("creates another key of a consumer, with a note", async () => {
    mock();
    const { data, response } = await createKey("web-shop", "second laptop");
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(data).toMatchObject({
      consumerName: "web-shop",
      key: { note: "second laptop" },
    });
    expect((await consumer("web-shop")).keys).toHaveLength(2);
    expect(
      (await read("orders")).access.find((a) => a.consumerName === "web-shop")!
        .keys,
    ).toHaveLength(2);
  });

  it("refuses a key for a missing consumer or a long note", async () => {
    mock();
    await expect(createKey("nobody")).rejects.toMatchObject({ status: 404 });
    await expect(createKey("web-shop", "x".repeat(201))).rejects.toMatchObject({
      status: 422,
      problem: { errors: [{ field: "note" }] },
    });
  });

  it("keeps a revoked key as revoking until the cluster has caught up", async () => {
    mock("editor", 60_000);
    await revoke("back-office", "77c1");
    expect((await consumer("back-office")).keys).toMatchObject([
      { id: "77c1", status: "revoking" },
    ]);
    expect(
      (await read("orders")).access.find(
        (a) => a.consumerName === "back-office",
      )!.keys[0],
    ).toMatchObject({ status: "revoking" });
    // Revoking what is being revoked is not an error.
    expect((await revoke("back-office", "77c1")).response.status).toBe(202);
  });

  it("drops a revoked key once settled", async () => {
    mock();
    await revoke("back-office", "77c1");
    expect((await consumer("back-office")).keys).toEqual([]);
  });

  it("answers 404 for a key of another consumer", async () => {
    mock();
    await expect(revoke("web-shop", "77c1")).rejects.toMatchObject({
      status: 404,
    });
    await expect(revoke("nobody", "77c1")).rejects.toMatchObject({
      status: 404,
    });
  });

  it("removes an access: removing, then gone", async () => {
    mock("editor", 60_000);
    expect((await remove("orders", "back-office")).response.status).toBe(202);
    expect((await read("orders")).access).toMatchObject([
      { consumerName: "web-shop", status: "active" },
      { consumerName: "back-office", status: "removing" },
    ]);
    expect((await consumer("back-office")).apis).toMatchObject([
      { apiName: "orders", status: "removing" },
    ]);
    expect((await read("orders")).accessCount).toBe(1);
  });

  it("completes the removal of an access", async () => {
    mock();
    await remove("orders", "back-office");
    expect((await read("orders")).access).toHaveLength(1);
    expect((await consumer("back-office")).apis).toEqual([]);
  });

  it("answers 404 for an access that does not exist", async () => {
    mock();
    await expect(remove("orders", "nobody")).rejects.toMatchObject({
      status: 404,
    });
    await expect(remove("missing", "web-shop")).rejects.toMatchObject({
      status: 404,
    });
  });

  it("grants an access to an existing consumer, once", async () => {
    mock();
    expect((await grant("payments", "back-office")).response.status).toBe(202);
    expect((await grant("payments", "back-office")).response.status).toBe(202);
    expect(
      (await read("payments")).access.filter(
        (a) => a.consumerName === "back-office",
      ),
    ).toHaveLength(1);
    await expect(grant("payments", "nobody")).rejects.toMatchObject({
      status: 404,
    });
    await expect(grant("missing", "web-shop")).rejects.toMatchObject({
      status: 404,
    });
  });

  it("does not let a reader change accesses or keys", async () => {
    mock("read-only");
    for (const refused of [
      () => addKey("orders", "mobile-app"),
      () => createKey("web-shop"),
      () => revoke("web-shop", "3fa9"),
      () => remove("orders", "web-shop"),
      () => grant("orders", "web-shop"),
    ]) {
      await expect(refused()).rejects.toMatchObject({ status: 403 });
    }
  });

  it("refuses a name that an access refers to when a Consumer is created", async () => {
    const state = mock();
    state.consumers.pop();
    await expect(
      api.POST("/consumers", { body: { name: "back-office" } }),
    ).rejects.toMatchObject({ status: 409, problem: { code: "nameTaken" } });
  });
});

const deleteConsumer = (consumerName: string) =>
  api.DELETE("/consumers/{consumerName}", {
    params: { path: { consumerName } },
  });

describe("mocked deletion of a consumer", () => {
  it("shows `deleting`, with its keys and accesses going, until it is gone", async () => {
    mock("editor", 60_000);
    expect((await deleteConsumer("web-shop")).response.status).toBe(202);
    const during = await consumer("web-shop");
    expect(during.deleting).toBe(true);
    expect(during.keys.map(({ status }) => status)).toEqual(["revoking"]);
    expect(
      (await read("orders")).access.find((a) => a.consumerName === "web-shop"),
    ).toMatchObject({ status: "removing" });
    // Again: not an error. A new key or access is refused.
    expect((await deleteConsumer("web-shop")).response.status).toBe(202);
    await expect(createKey("web-shop")).rejects.toMatchObject({
      status: 409,
      problem: { code: "resourceDeleting" },
    });
    await expect(
      api.POST("/consumers", { body: { name: "web-shop" } }),
    ).rejects.toMatchObject({
      status: 409,
      problem: { code: "resourceDeleting" },
    });
  });

  it("removes the consumer, its keys and its accesses once settled", async () => {
    mock("editor", 0);
    await deleteConsumer("web-shop");
    await expect(
      api.GET("/consumers/{consumerName}", path("", "web-shop")),
    ).rejects.toMatchObject({ status: 404 });
    const names = (await api.GET("/consumers")).data!.items.map((c) => c.name);
    expect(names).toEqual(["back-office"]);
    expect((await read("orders")).access.map((a) => a.consumerName)).toEqual([
      "back-office",
    ]);
    expect((await read("orders")).accessCount).toBe(1);
    await expect(deleteConsumer("web-shop")).rejects.toMatchObject({
      status: 404,
    });
  });

  it("does not let a reader delete", async () => {
    mock("read-only");
    await expect(deleteConsumer("web-shop")).rejects.toMatchObject({
      status: 403,
    });
  });
});
