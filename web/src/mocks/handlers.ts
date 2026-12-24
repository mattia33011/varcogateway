// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { HttpResponse } from "msw";
import { createOpenApiHttp } from "openapi-msw";

import type { Schemas } from "@/api/client";
import type { paths } from "@/api/schema.gen";
import {
  conflicts,
  deployBlockers,
  draftErrors,
  sameAddress,
} from "@/mocks/checks";
import { apiYaml } from "@/mocks/api-yaml";
import { accessHandlers } from "@/mocks/handlers.access";
import { operateHandlers } from "@/mocks/handlers.operate";
import { requestHandlers } from "@/mocks/handlers.requests";
import {
  checkName,
  forbidden,
  notFound,
  problem,
  unauthenticated,
} from "@/mocks/problems";
import { newDraft, type MockState } from "@/mocks/state";

const base = "/api/v1";

/** The draft revision after a change. */
const next = (revision: string) => String(Number(revision) + 1);

// Key order does not matter in a draft.
const canonical = (value: unknown): string =>
  JSON.stringify(value, (_key, item: unknown) =>
    item && typeof item === "object" && !Array.isArray(item)
      ? Object.fromEntries(Object.entries(item).sort())
      : item,
  );

/** Brings what a list shows in line with the draft and the deployed version. */
function refresh(state: MockState, api: Schemas["Api"]) {
  const shown = api.deployedSpec ?? api.draft;
  api.pendingChanges =
    api.deployedSpec !== undefined &&
    canonical(api.draft) !== canonical(api.deployedSpec);
  api.protection = shown.protection;
  if (shown.address) {
    api.address = shown.address;
  } else {
    delete api.address;
  }
  if (shown.backend) {
    api.backend = shown.backend;
  } else {
    delete api.backend;
  }
  if (shown.rateLimit) {
    api.rateLimit = shown.rateLimit;
  } else {
    delete api.rateLimit;
  }
  api.warnings = conflicts(state, api.name, api.draft);
  api.deployBlockers = deployBlockers(state, api.name, api.draft);
}

function summary(api: Schemas["Api"]): Schemas["ApiSummary"] {
  const {
    draft: _draft,
    draftRevision: _revision,
    deployedSpec: _deployed,
    url: _url,
    access: _access,
    deployBlockers: _blockers,
    ...rest
  } = api;
  return rest;
}

/**
 * Handlers over an in-memory state. Operations arrive with the screens that use
 * them; until then the last handler answers for them.
 */
export function createHandlers(
  state: MockState,
  {
    onLogout,
    settleAfter = 4_000,
  }: { onLogout?: () => void; settleAfter?: number } = {},
) {
  // Paths, parameters and bodies are checked against the contract.
  const http = createOpenApiHttp<paths>({ baseUrl: base });

  function record(
    action: Schemas["HistoryEntry"]["action"],
    resourceType: Schemas["ResourceType"],
    resourceName: string,
    relatedName?: string,
  ) {
    state.history.unshift({
      id: String(state.history.length + 1),
      time: new Date().toISOString(),
      actor: state.me.user,
      action,
      resourceType,
      resourceName,
      ...(relatedName && { relatedName }),
      outcome: "success",
      confirmed: true,
    });
  }

  const allowed = (action: Schemas["Action"]) =>
    state.me.actions.includes(action);

  const find = (name: string) => state.apis.find((api) => api.name === name);

  const access = accessHandlers(http, {
    state,
    settleAfter,
    allowed,
    find,
    record,
  });

  const requests = requestHandlers(http, {
    state,
    settleAfter,
    allowed,
    find,
    record,
    syncConsumers: access.syncConsumers,
  });

  // Deploys under way, and when the cluster has caught up with them.
  const settling = new Map<Schemas["Api"], number>();
  // The same for withdrawals, after which nothing is exposed any more.
  const withdrawing = new Map<Schemas["Api"], number>();

  // Deletions under way: the API goes, with its accesses.
  const deleting = new Map<Schemas["Api"], number>();

  function settle() {
    access.settle();
    requests.settle();
    for (const [api, due] of deleting) {
      if (Date.now() < due) {
        continue;
      }
      deleting.delete(api);
      settling.delete(api);
      withdrawing.delete(api);
      state.apis.splice(state.apis.indexOf(api), 1);
      // Its Keys and Consumers stay; only the Accesses to it went.
      access.syncConsumers();
    }
    for (const [api, due] of settling) {
      if (Date.now() < due) {
        continue;
      }
      settling.delete(api);
      api.status = "ready";
      delete api.reason;
      delete api.previousAddress;
    }
    for (const [api, due] of withdrawing) {
      if (Date.now() < due) {
        continue;
      }
      withdrawing.delete(api);
      delete api.status;
      delete api.reason;
      delete api.previousAddress;
    }
  }

  /** The API to change, or why it cannot be changed. */
  function writable(name: string, action: Schemas["Action"], revision: string) {
    if (!allowed(action)) {
      return { refused: forbidden() };
    }
    const api = find(name);
    if (!api) {
      return { refused: notFound() };
    }
    if (api.status === "deleting") {
      return {
        refused: problem(409, "resourceDeleting", "The API is being deleted."),
      };
    }
    if (api.draftRevision !== revision) {
      return {
        refused: problem(409, "revisionMismatch", "The draft has changed."),
      };
    }
    return { api };
  }

  return [
    // The session and the minimum permissions come before any operation. A
    // handler that answers nothing leaves the request to the next ones.
    http.untyped.all(`${base}/*`, ({ request }) => {
      if (!state.reachable) {
        return HttpResponse.error();
      }
      if (!state.signedIn) {
        return unauthenticated();
      }
      const path = new URL(request.url).pathname.slice(base.length);
      if (!state.me.canEnter) {
        return path === "/me" ? undefined : forbidden();
      }
      // A Developer has no other operation than their own.
      const own =
        /^\/(me(\/applications)?|changes|catalog(\/.*)?|requests(\/.*)?|consumers\/[^/]+\/keys(\/.*)?)$/;
      return state.me.level === "developer" && !own.test(path)
        ? forbidden()
        : undefined;
    }),
    // Login is a navigation, which mocks cannot answer: see mock-login.ts.
    http.untyped.post("/auth/logout", () => {
      if (!state.reachable) {
        return HttpResponse.error();
      }
      if (!state.signedIn) {
        return unauthenticated();
      }
      state.signedIn = false;
      onLogout?.();
      return new HttpResponse(null, { status: 204 });
    }),

    http.get("/me", ({ response }) => response(200).json(state.me)),
    http.get("/gateways", ({ response }) =>
      response(200).json({ items: state.gateways }),
    ),
    http.get("/backend-services", ({ response }) =>
      response(200).json({ items: state.backendServices }),
    ),

    http.get("/apis", ({ response }) => {
      settle();
      return response(200).json({ items: state.apis.map(summary) });
    }),
    http.post("/apis", async ({ request, response }) => {
      if (!allowed("apis.create")) {
        return response.untyped(forbidden());
      }
      const { name } = await request.json();
      const refused = checkName(
        name,
        state.apis.map((api) => ({
          name: api.name,
          deleting: api.status === "deleting",
        })),
      );
      if (refused) {
        return response.untyped(refused);
      }
      const api = newDraft(name);
      state.apis.push(api);
      record("api.create", "api", name);
      return response(201).json(api);
    }),
    http.get("/apis/{apiName}", ({ params, response }) => {
      settle();
      const api = find(params.apiName);
      return api ? response(200).json(api) : response.untyped(notFound());
    }),
    http.get("/apis/{apiName}/yaml", ({ params, response }) => {
      settle();
      const api = find(params.apiName);
      return api
        ? new HttpResponse(apiYaml(api), {
            headers: { "Content-Type": "application/yaml" },
          })
        : response.untyped(notFound());
    }),
    http.delete("/apis/{apiName}", ({ params, response }) => {
      if (!allowed("apis.delete")) {
        return response.untyped(forbidden());
      }
      const api = find(params.apiName);
      if (!api) {
        return response.untyped(notFound());
      }
      // Deleting one that is being deleted is not an error.
      if (api.status !== "deleting") {
        api.status = "deleting";
        delete api.reason;
        delete api.previousAddress;
        for (const item of api.access) {
          item.status = "removing";
          delete item.reason;
        }
        api.accessCount = 0;
        settling.delete(api);
        withdrawing.delete(api);
        access.syncConsumers();
        deleting.set(api, Date.now() + settleAfter);
        record("api.delete", "api", api.name);
      }
      return response(202).empty();
    }),
    http.put("/apis/{apiName}/draft", async ({ params, request, response }) => {
      const { draft, draftRevision } = await request.json();
      const { api, refused } = writable(
        params.apiName,
        "apis.update",
        draftRevision,
      );
      if (!api) {
        return response.untyped(refused);
      }
      const errors = draftErrors(state, draft);
      if (errors.length > 0) {
        const message = "The draft is not valid.";
        return response.untyped(
          problem(422, "validationFailed", message, { errors }),
        );
      }
      if (canonical(draft) !== canonical(api.draft)) {
        api.draft = draft;
        api.draftRevision = next(api.draftRevision);
        refresh(state, api);
      }
      record("api.saveDraft", "api", api.name);
      return response(200).json(api);
    }),
    http.post(
      "/apis/{apiName}/deploy",
      async ({ params, request, response }) => {
        const { draftRevision } = await request.json();
        const { api, refused } = writable(
          params.apiName,
          "apis.deploy",
          draftRevision,
        );
        if (!api) {
          return response.untyped(refused);
        }
        const blockers = deployBlockers(state, api.name, api.draft);
        if (blockers.length > 0) {
          return response.untyped(
            problem(422, "deployBlocked", "The API cannot be deployed.", {
              blockers,
            }),
          );
        }
        const before = api.deployedSpec?.address;
        if (before && !sameAddress(before, api.draft.address)) {
          api.previousAddress = before;
        }
        api.deployed = true;
        api.deployedSpec = structuredClone(api.draft);
        api.url = `https://${api.draft.address?.host}${api.draft.address?.pathPrefix}`;
        api.status = "waiting";
        api.reason = {
          code: "waitingForController",
          message: "The cluster has not applied the deploy yet.",
        };
        refresh(state, api);
        withdrawing.delete(api);
        settling.set(api, Date.now() + settleAfter);
        record("api.deploy", "api", api.name);
        return response(202).json(api);
      },
    ),
    http.post("/apis/{apiName}/withdraw", ({ params, response }) => {
      if (!allowed("apis.deploy")) {
        return response.untyped(forbidden());
      }
      const api = find(params.apiName);
      if (!api) {
        return response.untyped(notFound());
      }
      if (api.status === "deleting") {
        return response.untyped(
          problem(409, "resourceDeleting", "The API is being deleted."),
        );
      }
      if (!api.deployed) {
        return response.untyped(
          problem(409, "notDeployed", "The API is not deployed."),
        );
      }
      // Only `deployed` goes: the draft and the accesses stay.
      api.deployed = false;
      delete api.deployedSpec;
      delete api.url;
      api.status = "withdrawing";
      api.reason = {
        code: "waitingForController",
        message: "The cluster has not removed the route yet.",
      };
      settling.delete(api);
      refresh(state, api);
      withdrawing.set(api, Date.now() + settleAfter);
      record("api.withdraw", "api", api.name);
      return response(202).json(api);
    }),
    http.post(
      "/apis/{apiName}/discard-changes",
      async ({ params, request, response }) => {
        const { draftRevision } = await request.json();
        const { api, refused } = writable(
          params.apiName,
          "apis.update",
          draftRevision,
        );
        if (!api) {
          return response.untyped(refused);
        }
        if (!api.deployedSpec) {
          return response.untyped(
            problem(409, "notDeployed", "The API is not deployed."),
          );
        }
        api.draft = structuredClone(api.deployedSpec);
        api.draftRevision = next(api.draftRevision);
        refresh(state, api);
        record("api.discardChanges", "api", api.name);
        return response(200).json(api);
      },
    ),

    ...operateHandlers(http, { state, allowed, find, record }),
    ...access.handlers,
    ...requests.handlers,
    http.get("/consumers", ({ response }) => {
      settle();
      return response(200).json({ items: state.consumers });
    }),
    http.post("/consumers", async ({ request, response }) => {
      if (!allowed("consumers.create")) {
        return response.untyped(forbidden());
      }
      const { name } = await request.json();
      const refused = checkName(name, state.consumers);
      if (refused) {
        return response.untyped(refused);
      }
      // What an access refers to is not free: a new Consumer would inherit it.
      if (
        state.apis.some(({ access }) =>
          access.some((item) => item.consumerName === name),
        )
      ) {
        return response.untyped(
          problem(
            409,
            "nameTaken",
            "An API or a key still refers to a consumer with this name: it would inherit them.",
          ),
        );
      }
      const consumer = { name, deleting: false, keys: [], apis: [] };
      state.consumers.push(consumer);
      record("consumer.create", "consumer", name);
      return response(201).json(consumer);
    }),
    http.get("/consumers/{consumerName}", ({ params, response }) => {
      settle();
      const consumer = state.consumers.find(
        (item) => item.name === params.consumerName,
      );
      return consumer
        ? response(200).json(consumer)
        : response.untyped(notFound());
    }),

    http.get("/history", ({ query, response }) => {
      const type = query.get("resourceType");
      const name = query.get("resourceName");
      const invalid = name && checkName(name, []);
      if (invalid) {
        return response.untyped(invalid);
      }
      const limit = Number(query.get("limit") ?? 50);
      const start = Number(query.get("cursor") ?? 0);
      const matching = state.history.filter(
        (entry) =>
          (!type || entry.resourceType === type) &&
          (!name || entry.resourceName === name),
      );
      const end = start + limit;
      return response(200).json({
        items: matching.slice(start, end),
        ...(end < matching.length && { nextCursor: String(end) }),
      });
    }),

    // Open, and silent: the state changes only when it is read.
    http.untyped.get(
      `${base}/changes`,
      () =>
        new HttpResponse(new ReadableStream(), {
          headers: { "Content-Type": "text/event-stream" },
        }),
    ),

    // Nothing of the API reaches a real backend while mocking.
    http.untyped.all(`${base}/*`, () =>
      problem(501, "internal", "This operation is not mocked yet."),
    ),
  ];
}
