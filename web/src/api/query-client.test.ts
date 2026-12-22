// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { MutationObserver } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";

import { api, body } from "@/api/client";
import { apisQuery, meQuery } from "@/api/queries";
import { createQueryClient } from "@/api/query-client";
import { createHandlers } from "@/mocks/handlers";
import { createState } from "@/mocks/state";
import { server } from "@/test/server";

function setup() {
  const state = createState("editor");
  server.use(...createHandlers(state));
  const onUnauthorized = vi.fn();
  return { state, onUnauthorized, client: createQueryClient(onUnauthorized) };
}

const create = async () =>
  body(await api.POST("/apis", { body: { name: "bookings" } }));

describe("query client", () => {
  it("reports a query without a session", async () => {
    const { state, onUnauthorized, client } = setup();
    state.signedIn = false;
    await expect(client.fetchQuery(apisQuery)).rejects.toThrow();
    expect(onUnauthorized).toHaveBeenCalledOnce();
  });

  it("reports a change without a session", async () => {
    const { state, onUnauthorized, client } = setup();
    state.signedIn = false;
    const change = new MutationObserver(client, { mutationFn: create });
    await expect(change.mutate()).rejects.toThrow();
    expect(onUnauthorized).toHaveBeenCalledOnce();
  });

  it("reads the permissions again after a refusal", async () => {
    const { state, onUnauthorized, client } = setup();
    await client.fetchQuery(meQuery);
    state.me.actions = [];
    const change = new MutationObserver(client, { mutationFn: create });
    await expect(change.mutate()).rejects.toThrow();
    expect(client.getQueryState(meQuery.queryKey)?.isInvalidated).toBe(true);
    expect(onUnauthorized).not.toHaveBeenCalled();
  });
});
