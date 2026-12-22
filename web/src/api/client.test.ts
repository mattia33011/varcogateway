// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { api, ApiError, body } from "@/api/client";
import { mayPass } from "@/api/query-client";
import { server } from "@/test/server";

describe("API client", () => {
  it("throws the problem of a refused request", async () => {
    server.use(
      http.get("/api/v1/me", () =>
        HttpResponse.json(
          { title: "No session", status: 401, code: "unauthenticated" },
          {
            status: 401,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const error: unknown = await api.GET("/me").catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: 401,
      message: "No session",
      problem: { code: "unauthenticated" },
    });
  });

  it("copes with a failure that is not a problem document", async () => {
    server.use(
      http.get("/api/v1/me", () =>
        HttpResponse.text("bad gateway", { status: 502 }),
      ),
    );
    await expect(api.GET("/me")).rejects.toMatchObject({
      status: 502,
      problem: undefined,
    });
  });

  it("returns the body of a success", async () => {
    server.use(
      http.get("/api/v1/apis", () => HttpResponse.json({ items: [] })),
    );
    expect(body(await api.GET("/apis"))).toEqual({ items: [] });
  });

  it.each([
    [401, false],
    [404, false],
    [501, false],
    [500, true],
    [503, true],
  ])("after a %i asks again: %s", (status, again) => {
    expect(mayPass(new ApiError(status))).toBe(again);
  });

  it("asks again when there was no answer", () => {
    expect(mayPass(new TypeError("Failed to fetch"))).toBe(true);
  });
});
