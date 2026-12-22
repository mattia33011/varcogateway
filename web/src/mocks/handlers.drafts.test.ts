// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from "vitest";

import { api, body, type Schemas } from "@/api/client";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { server } from "@/test/server";

const mock = (scenario: MockScenario = "editor") =>
  server.use(...createHandlers(createState(scenario), { settleAfter: 0 }));

const path = (apiName: string) => ({ params: { path: { apiName } } });
const read = async (name: string) =>
  body(await api.GET("/apis/{apiName}", path(name)));
const save = (name: string, draftRevision: string, draft: Schemas["ApiSpec"]) =>
  api.PUT("/apis/{apiName}/draft", {
    ...path(name),
    body: { draftRevision, draft },
  });
const deploy = (name: string, draftRevision: string) =>
  api.POST("/apis/{apiName}/deploy", {
    ...path(name),
    body: { draftRevision },
  });
const discard = (name: string, draftRevision: string) =>
  api.POST("/apis/{apiName}/discard-changes", {
    ...path(name),
    body: { draftRevision },
  });

const withdraw = (name: string) =>
  api.POST("/apis/{apiName}/withdraw", path(name));

const complete: Schemas["ApiSpec"] = {
  address: {
    gateway: { namespace: "gateways", name: "public" },
    host: "api.example.com",
    pathPrefix: "/reports",
  },
  backend: {
    type: "service",
    service: { namespace: "shop", name: "catalog", port: 80 },
  },
  protection: "protected",
};

describe("mocked drafts", () => {
  beforeEach(() => mock());

  it("saves a draft, deploys it and reaches ready", async () => {
    const saved = body(await save("reports", "1", complete));
    expect(saved).toMatchObject({ draftRevision: "2", deployBlockers: [] });
    expect(body(await deploy("reports", "2"))).toMatchObject({
      deployed: true,
      status: "waiting",
      pendingChanges: false,
    });
    expect((await read("reports")).status).toBe("ready");
  });

  it("keeps changes to a deployed API pending until discarded", async () => {
    const before = await read("orders");
    const changed = body(
      await save("orders", "1", { ...before.draft, timeoutSeconds: 5 }),
    );
    expect(changed.pendingChanges).toBe(true);
    expect(body(await discard("orders", "2"))).toMatchObject({
      pendingChanges: false,
      draft: before.draft,
      draftRevision: "3",
    });
  });

  it("withdraws a deployed API and keeps its draft", async () => {
    const before = await read("orders");
    expect(body(await withdraw("orders"))).toMatchObject({
      deployed: false,
      status: "withdrawing",
      draft: before.draft,
    });
    expect(await read("orders")).not.toHaveProperty("status");
    await expect(withdraw("orders")).rejects.toMatchObject({
      status: 409,
      problem: { code: "notDeployed" },
    });
  });

  it("takes a service without a namespace as one of Varco", async () => {
    const { namespace: _namespace, ...service } = complete.backend!.service!;
    const saved = body(
      await save("reports", "1", {
        ...complete,
        backend: { type: "service", service },
      }),
    );
    expect(saved.deployBlockers).toEqual([]);
  });

  it("refuses an outdated revision", async () => {
    for (const refused of [
      () => save("reports", "0", complete),
      () => deploy("reports", "0"),
      () => discard("orders", "0"),
    ]) {
      await expect(refused()).rejects.toMatchObject({
        status: 409,
        problem: { code: "revisionMismatch" },
      });
    }
  });

  it("refuses a blocked deploy and writes nothing", async () => {
    await expect(deploy("orders-next", "1")).rejects.toMatchObject({
      status: 422,
      problem: {
        code: "deployBlocked",
        blockers: [
          { code: "referenceGrantMissing" },
          { code: "addressConflict" },
        ],
      },
    });
    expect((await read("orders-next")).deployed).toBe(false);
  });

  it("keeps the previous address while a moved API is waiting", async () => {
    const before = await read("orders");
    await save("orders", "1", {
      ...before.draft,
      address: { ...before.draft.address, pathPrefix: "/shop" },
    });
    expect(body(await deploy("orders", "2")).previousAddress).toEqual(
      before.address,
    );
    expect((await read("orders")).previousAddress).toBeUndefined();
  });

  it("says which field cannot be saved", async () => {
    await expect(
      save("reports", "1", {
        ...complete,
        backend: { type: "service", service: { namespace: "kube-system" } },
      }),
    ).rejects.toMatchObject({
      status: 422,
      problem: { errors: [{ field: "draft.backend.service.namespace" }] },
    });
  });
});

it("lets a reader change no draft", async () => {
  mock("read-only");
  await expect(save("reports", "1", complete)).rejects.toMatchObject({
    status: 403,
  });
  await expect(deploy("payments", "2")).rejects.toMatchObject({ status: 403 });
});
