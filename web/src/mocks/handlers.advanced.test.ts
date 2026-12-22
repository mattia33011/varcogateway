// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from "vitest";

import { api, body } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { server } from "@/test/server";

function mock(scenario: MockScenario = "editor") {
  const state = createState(scenario);
  server.use(...createHandlers(state, { settleAfter: 1_000 }));
  return state;
}

afterEach(() => vi.restoreAllMocks());

const path = (apiName: string) => ({ params: { path: { apiName } } });
const yaml = (name: string) =>
  api.GET("/apis/{apiName}/yaml", { ...path(name), parseAs: "text" });
const remove = (name: string) => api.DELETE("/apis/{apiName}", path(name));
const list = async () => body(await api.GET("/apis")).items;

/** As when the cluster has caught up. */
const later = () => vi.spyOn(Date, "now").mockReturnValue(Date.now() + 2_000);

describe("mocked YAML view", () => {
  it("serves the Api resource as the server does", async () => {
    mock();
    const { data } = await yaml("orders");
    expect(data).toMatch(/^apiVersion: varcogateway\.dev\/v1alpha1$/m);
    expect(data).toMatch(/^kind: Api$/m);
    expect(data).toMatch(/^ {2}name: orders$/m);
    expect(data).toMatch(/^ {2}deployed:$/m);
    expect(data).toMatch(/^ {6}pathPrefix: \/orders$/m);
  });

  it("leaves no value or hash of a key, nor the keys at all", async () => {
    mock();
    const { data } = await yaml("orders");
    expect(data).not.toMatch(/value|hash|vk_/i);
    expect(data).toMatch(/consumerName:/);
  });

  it("shows a draft without a deployed version, and answers 404 for none", async () => {
    mock();
    const { data } = await yaml("reports");
    expect(data).not.toMatch(/deployed:/);
    await expect(yaml("nothing")).rejects.toMatchObject({ status: 404 });
  });

  it("answers as a signed-out person is answered", async () => {
    mock("signed-out");
    await expect(yaml("orders")).rejects.toMatchObject({ status: 401 });
  });
});

describe("mocked API delete", () => {
  it("keeps the API as `deleting` until the cluster has caught up", async () => {
    const state = mock();
    const before = state.consumers.length;
    expect((await remove("orders")).response.status).toBe(202);
    const now = (await list()).find(({ name }) => name === "orders");
    expect(now?.status).toBe("deleting");
    expect(state.history[0]).toMatchObject({
      action: "api.delete",
      resourceName: "orders",
    });
    later();
    expect((await list()).map(({ name }) => name)).not.toContain("orders");
    await expect(
      api.GET("/apis/{apiName}", path("orders")),
    ).rejects.toMatchObject({ status: 404 });
    // Consumers stay, and no longer list the API.
    expect(state.consumers).toHaveLength(before);
    for (const consumer of state.consumers) {
      expect(consumer.apis.map(({ apiName }) => apiName)).not.toContain(
        "orders",
      );
    }
  });

  it("deletes a draft too, and a second delete is not an error", async () => {
    mock();
    expect((await remove("reports")).response.status).toBe(202);
    expect((await remove("reports")).response.status).toBe(202);
  });

  it("refuses a read-only person, and an API that is not there", async () => {
    mock("read-only");
    await expect(remove("orders")).rejects.toMatchObject({ status: 403 });
    mock();
    await expect(remove("nothing")).rejects.toMatchObject({ status: 404 });
  });

  it("makes the accesses `removing` meanwhile, and refuses a withdraw", async () => {
    const state = mock();
    await remove("orders");
    const orders = state.apis.find(({ name }) => name === "orders")!;
    for (const access of orders.access) {
      expect(access.status).toBe("removing");
    }
    await expect(
      api.POST("/apis/{apiName}/withdraw", path("orders")),
    ).rejects.toMatchObject({ status: 409 });
  });
});
