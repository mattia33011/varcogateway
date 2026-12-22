// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { api, body } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { server } from "@/test/server";

const as = (scenario: MockScenario) =>
  server.use(...createHandlers(createState(scenario)));

const create = () => api.POST("/apis", { body: { name: "bookings" } });
const logout = () =>
  fetch("http://localhost:5173/auth/logout", { method: "POST" });

describe("mocked session", () => {
  it("asks who is signed out to sign in", async () => {
    as("signed-out");
    await expect(api.GET("/me")).rejects.toMatchObject({
      status: 401,
      problem: { code: "unauthenticated" },
    });
    await expect(api.GET("/apis")).rejects.toMatchObject({ status: 401 });
  });

  it("only tells who has no access who they are", async () => {
    as("no-access");
    expect(body(await api.GET("/me"))).toMatchObject({
      canEnter: false,
      actions: [],
    });
    await expect(api.GET("/apis")).rejects.toMatchObject({
      status: 403,
      problem: { code: "forbidden" },
    });
  });

  it("lets a reader read and nothing else", async () => {
    as("read-only");
    expect(body(await api.GET("/me"))).toMatchObject({
      canEnter: true,
      actions: [],
    });
    expect(body(await api.GET("/apis")).items).not.toHaveLength(0);
    await expect(create()).rejects.toMatchObject({ status: 403 });
    await expect(
      api.POST("/consumers", { body: { name: "mobile-app" } }),
    ).rejects.toMatchObject({ status: 403 });
  });

  it("ends the session on logout", async () => {
    as("editor");
    await expect(create()).resolves.toBeDefined();
    expect((await logout()).status).toBe(204);
    await expect(api.GET("/me")).rejects.toMatchObject({ status: 401 });
  });

  it("can stop answering", async () => {
    as("unreachable");
    await expect(api.GET("/me")).rejects.toBeInstanceOf(TypeError);
  });
});
