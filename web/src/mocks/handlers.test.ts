// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from "vitest";

import { api, body } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState } from "@/mocks/state";
import { server } from "@/test/server";

const create = (name: string) => api.POST("/apis", { body: { name } });

describe("mocked backend", () => {
  beforeEach(() => server.use(...createHandlers(createState())));

  it("remembers a created API and records it", async () => {
    expect(body(await create("bookings"))).toMatchObject({
      name: "bookings",
      deployed: false,
    });
    const { items } = body(await api.GET("/apis"));
    expect(items.map((item) => item.name)).toContain("bookings");
    expect(items[0]).not.toHaveProperty("draft");

    const read = await api.GET("/apis/{apiName}", {
      params: { path: { apiName: "bookings" } },
    });
    expect(body(read).draft).toEqual({ protection: "protected" });

    const history = await api.GET("/history", {
      params: { query: { limit: 1 } },
    });
    expect(body(history)).toMatchObject({
      items: [{ action: "api.create", resourceName: "bookings" }],
      nextCursor: "1",
    });
  });

  it("tells the related resource of an entry", async () => {
    const history = await api.GET("/history", {
      params: { query: { resourceType: "api", resourceName: "orders" } },
    });
    expect(body(history).items[0]).toMatchObject({
      action: "access.grant",
      relatedName: "back-office",
    });
  });

  it("remembers a created consumer", async () => {
    await api.POST("/consumers", { body: { name: "mobile-app" } });
    const read = await api.GET("/consumers/{consumerName}", {
      params: { path: { consumerName: "mobile-app" } },
    });
    expect(body(read).keys).toEqual([]);
  });

  it.each([
    ["orders", 409, "nameTaken"],
    ["legacy", 409, "resourceDeleting"],
    ["Not Valid", 422, "validationFailed"],
  ])("refuses the name %s", async (name, status, code) => {
    await expect(create(name)).rejects.toMatchObject({
      status,
      problem: { code },
    });
  });

  it("says which field is not valid", async () => {
    await expect(create("Not Valid")).rejects.toMatchObject({
      problem: { errors: [{ field: "name" }] },
    });
  });

  it("answers for what is missing", async () => {
    await expect(
      api.GET("/apis/{apiName}", { params: { path: { apiName: "none" } } }),
    ).rejects.toMatchObject({ status: 404 });
    await expect(
      api.GET("/apis/{apiName}/yaml", {
        params: { path: { apiName: "none" } },
        parseAs: "text",
      }),
    ).rejects.toMatchObject({ status: 404 });
  });
});
