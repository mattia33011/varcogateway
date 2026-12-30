// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { createOpenApiHttp } from "openapi-msw";

import type { Schemas } from "@/api/client";
import type { paths } from "@/api/schema.gen";
import { receivedPath } from "@/apis/backend-path";
import { conflicts, deployBlockers, gatewayOf, refresh } from "@/mocks/checks";
import { checkName, forbidden, notFound, problem } from "@/mocks/problems";
import { promotedDraft, refreshEnvironments } from "@/mocks/promotion";
import { newDraft, type MockState } from "@/mocks/state";

type Http = ReturnType<typeof createOpenApiHttp<paths>>;
type Api = Schemas["Api"];

function recordingOf(state: MockState, api: Api): Schemas["Recording"] {
  const found = state.recordings[api.name];
  const canStall = state.recordingCanStall || undefined;
  if (found) {
    return {
      canStall,
      endedBecause: found.endedBecause,
      state: found.active ? "recording" : "ended",
      startedBy: state.me.user,
      startedAt: found.startedAt,
      endsAt: found.endsAt,
      total: found.calls.length,
      calls: found.calls.map(({ call }) => call),
    };
  }
  const ref = api.deployedSpec?.address?.gateway;
  return {
    canStall,
    state:
      ref && gatewayOf(state, ref)?.driver === "core"
        ? "unsupported"
        : state.recordingEnabled
          ? "none"
          : "disabled",
    total: 0,
    calls: [],
  };
}

/** What a recording finds: an answer of the Backend and a refusal. */
function recordedCalls(api: Api, now: number): Schemas["RecordedCallDetail"][] {
  const prefix = api.deployedSpec?.address?.pathPrefix ?? "";
  const at = (ago: number) => new Date(now - ago).toISOString();
  return [
    {
      call: {
        id: 2,
        time: at(1_000),
        durationMs: 42.4,
        method: "POST",
        path: `${prefix}/7?token=hidden`,
        status: 201,
        consumer: "web-shop",
      },
      request: {
        headers: [
          { name: "authorization" },
          { name: "content-type", value: "application/json" },
        ],
        bodySize: 14,
        body: '{"quantity":2}',
        bodyCut: false,
      },
      response: {
        headers: [{ name: "content-type", value: "image/png" }],
        bodySize: 2048,
        bodyCut: false,
      },
    },
    {
      call: {
        id: 1,
        time: at(3_000),
        durationMs: 0.4,
        method: "GET",
        path: prefix,
        status: 401,
        error: "api key authentication failure: no API Key found",
      },
      request: { headers: [], bodySize: 0, bodyCut: false },
      response: {
        headers: [{ name: "content-type", value: "text/plain" }],
        bodySize: 21,
        body: "authentication failed",
        bodyCut: false,
      },
    },
  ];
}

/** Steps of each period: how many, and how many minutes each. */
const periods = { "1h": [30, 2], "24h": [48, 30], "7d": [56, 180] } as const;

/** Requests by the hour of the day, with a bad half hour: the same every time. */
function trafficOf(period: Schemas["TrafficPeriod"]): Schemas["Traffic"] {
  const [count, minutes] = periods[period];
  const now = Date.now();
  const points = Array.from({ length: count }, (_, index) => {
    const requests = Math.round(
      minutes * (14 + 9 * Math.sin(index / 5) + ((index * 7) % 5)),
    );
    return {
      time: new Date(
        now - (count - 1 - index) * minutes * 60_000,
      ).toISOString(),
      requests,
      backendErrors: index === count - 9 ? Math.round(requests / 4) : 0,
    };
  });
  const sum = (of: "requests" | "backendErrors") =>
    points.reduce((total, point) => total + point[of], 0);
  return {
    state: "ok",
    period,
    figures: {
      requests: sum("requests"),
      backendErrors: sum("backendErrors"),
      refusedNoKey: count * minutes * 2,
      refusedRateLimit: 14,
      latencyP50Ms: 42.3,
      latencyP95Ms: 181,
    },
    points,
  };
}

/** What a Gateway and its Backend would answer to a test request. */
function answer(
  api: Api,
  { method, path = "", key, previousAddress }: Schemas["TestRequest"],
  http: boolean,
): Schemas["TestResult"] {
  const spec = api.deployedSpec!;
  const address = (previousAddress && api.previousAddress) || spec.address!;
  const rest = path && !path.startsWith("/") ? `/${path}` : path;
  const base = {
    url: `${http ? "http" : "https"}://${address.host}${address.pathPrefix}${rest}`,
    durationMs: 48,
  };
  const backendPath = receivedPath(
    address.pathPrefix ?? "/",
    spec.rewritePrefix,
    rest,
  );
  if (api.certificateExpiring && rest === "/no-answer") {
    return {
      ...base,
      failure: { kind: "timeout", message: "Nothing answered in 30 seconds." },
      headers: [],
    };
  }
  if (spec.protection === "protected" && !key?.startsWith("vk_")) {
    const body = "api key authentication failure: no API Key found";
    return {
      ...base,
      backendPath,
      status: 401,
      answeredBy: "gateway",
      headers: [{ name: "Content-Type", value: "text/plain" }],
      contentType: "text/plain",
      body,
      bodySize: body.length,
      bodyCut: false,
    };
  }
  const body = method === "HEAD" ? "" : '{"items":[{"id":1,"total":12.5}]}';
  return {
    ...base,
    backendPath,
    status: 200,
    headers: [
      { name: "Content-Type", value: "application/json" },
      { name: "X-Request-Id", value: "7f3a" },
    ],
    contentType: "application/json",
    body,
    bodySize: body.length,
    bodyCut: false,
  };
}

/** What helps to run an API: its notes, a copy, a test request, its traffic. */
export function operateHandlers(
  http: Http,
  {
    state,
    allowed,
    find,
    record,
  }: {
    state: MockState;
    allowed: (action: Schemas["Action"]) => boolean;
    find: (name: string) => Api | undefined;
    record: (
      action: Schemas["HistoryEntry"]["action"],
      resourceType: Schemas["ResourceType"],
      resourceName: string,
      relatedName?: string,
    ) => void;
  },
) {
  const notDeployed = () =>
    problem(409, "notDeployed", "The API is not deployed: deploy it first.");

  return [
    http.get("/apis/{apiName}/deploy-notes", ({ params, response }) => {
      const api = find(params.apiName);
      if (!api) {
        return response.untyped(notFound());
      }
      const { backend, address } = api.draft;
      const down = state.apis.find(
        ({ backendDown }) =>
          backend?.type === "service" &&
          backendDown?.service === backend.service?.name &&
          backendDown?.namespace === backend.service?.namespace,
      )?.backendDown;
      const certificate = state.apis.find(
        ({ certificateExpiring }) =>
          address?.host && certificateExpiring?.host === address.host,
      )?.certificateExpiring;
      return response(200).json({
        ...(down && { backendDown: down }),
        ...(certificate && { certificateExpiring: certificate }),
      });
    }),

    http.post(
      "/apis/{apiName}/duplicate",
      async ({ params, request, response }) => {
        if (!allowed("apis.create")) {
          return response.untyped(forbidden());
        }
        const original = find(params.apiName);
        if (!original) {
          return response.untyped(notFound());
        }
        if (original.status === "deleting") {
          return response.untyped(
            problem(
              409,
              "resourceDeleting",
              "The API to duplicate is being deleted.",
            ),
          );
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
        const draft = structuredClone(original.draft);
        draft.protection = "protected";
        delete draft.address?.pathPrefix;
        const api: Api = {
          ...newDraft(name),
          draft,
          ...(draft.address && { address: draft.address }),
          ...(draft.backend && { backend: draft.backend }),
          ...(draft.rateLimit && { rateLimit: draft.rateLimit }),
          warnings: conflicts(state, name, draft),
          deployBlockers: deployBlockers(state, name, draft),
        };
        state.apis.push(api);
        record("api.duplicate", "api", name, original.name);
        return response(201).json(api);
      },
    ),

    http.post(
      "/apis/{apiName}/promote",
      async ({ params, request, response }) => {
        if (!allowed("apis.create")) {
          return response.untyped(forbidden());
        }
        const source = find(params.apiName);
        if (!source) {
          return response.untyped(notFound());
        }
        refreshEnvironments(state);
        const wanted = await request.json();
        const { promotion, deployedSpec } = source;
        if (!promotion || promotion.blocked || !deployedSpec) {
          return response.untyped(
            problem(
              409,
              "notPromotable",
              promotion?.blocked ?? "There is no environment after this one.",
            ),
          );
        }
        const target = promotion.targets.find(
          ({ apiName }) => apiName === wanted.name,
        );
        if (
          wanted.sourceRevision !== promotion.sourceRevision ||
          (wanted.targetRevision !== undefined &&
            wanted.targetRevision !== target?.draftRevision)
        ) {
          return response.untyped(
            problem(409, "revisionMismatch", "The draft has changed."),
          );
        }
        let api = target && find(target.apiName);
        if (wanted.targetRevision === undefined) {
          const refused = checkName(
            wanted.name,
            state.apis.map(({ name, status }) => ({
              name,
              deleting: status === "deleting",
            })),
          );
          if (refused) {
            return response.untyped(refused);
          }
          api = newDraft(wanted.name);
          api.draft.address = {
            ...(wanted.gateway && { gateway: wanted.gateway }),
            ...(wanted.host && { host: wanted.host }),
          };
          state.apis.push(api);
        }
        if (!api) {
          return response.untyped(notFound());
        }
        api.draft = promotedDraft(deployedSpec, api.draft);
        api.draftRevision = String(Number(api.draftRevision) + 1);
        api.promotedFrom = {
          apiName: source.name,
          exists: true,
          deployed: true,
          differences: [],
        };
        refresh(state, api);
        refreshEnvironments(state);
        record("api.promote", "api", api.name, source.name);
        return response(200).json(api);
      },
    ),

    http.post(
      "/apis/{apiName}/test-request",
      async ({ params, request, response }) => {
        if (!allowed("apis.test")) {
          return response.untyped(forbidden());
        }
        const api = find(params.apiName);
        if (!api) {
          return response.untyped(notFound());
        }
        if (!api.deployed) {
          return response.untyped(notDeployed());
        }
        const asked = await request.json();
        const invalid = (field: string, message: string) =>
          response.untyped(
            problem(422, "validationFailed", "The request is not valid.", {
              errors: [{ field, message }],
            }),
          );
        if (asked.path?.includes("..")) {
          return invalid(
            "path",
            "Cannot hold . or .. as a segment: it would leave the path of the API.",
          );
        }
        const own = asked.headers?.findIndex(({ name }) =>
          /^(host|connection|content-length)$/i.test(name),
        );
        if (own !== undefined && own >= 0) {
          return invalid(
            `headers.${own}.name`,
            "Is set by Varco: it cannot be chosen.",
          );
        }
        record("api.test", "api", api.name);
        const ref = api.deployedSpec?.address?.gateway;
        const plain = ref
          ? gatewayOf(state, ref)?.hosts.some(
              (host) =>
                host.name === api.deployedSpec?.address?.host &&
                host.protocol === "HTTP",
            )
          : false;
        const result = answer(api, asked, plain ?? false);
        const [entry] = state.history;
        entry!.method = asked.method;
        if (result.status) {
          entry!.status = result.status;
        } else {
          entry!.outcome = "failure";
        }
        return response(200).json(result);
      },
    ),

    http.get("/apis/{apiName}/recording", ({ params, response }) => {
      if (!allowed("apis.test")) {
        return response.untyped(forbidden());
      }
      const api = find(params.apiName);
      return api
        ? response(200).json(recordingOf(state, api))
        : response.untyped(notFound());
    }),

    http.post("/apis/{apiName}/recording", ({ params, response }) => {
      if (!allowed("apis.test")) {
        return response.untyped(forbidden());
      }
      const api = find(params.apiName);
      if (!api) {
        return response.untyped(notFound());
      }
      if (!api.deployed) {
        return response.untyped(notDeployed());
      }
      if (
        !["none", "recording", "ended"].includes(recordingOf(state, api).state)
      ) {
        return response.untyped(
          problem(
            409,
            "recordingRefused",
            "Recording is turned off in the configuration of Varco.",
          ),
        );
      }
      const now = Date.now();
      state.recordings[api.name] = {
        active: true,
        startedAt: new Date(now).toISOString(),
        endsAt: new Date(now + 15 * 60_000).toISOString(),
        calls: recordedCalls(api, now),
      };
      record("api.startRecording", "api", api.name);
      return response(200).json(recordingOf(state, api));
    }),

    http.delete("/apis/{apiName}/recording", ({ params, response }) => {
      if (!allowed("apis.test")) {
        return response.untyped(forbidden());
      }
      const recording = state.recordings[params.apiName];
      if (recording) {
        recording.active = false;
      }
      record("api.stopRecording", "api", params.apiName);
      return response(204).empty();
    }),

    http.get(
      "/apis/{apiName}/recording/calls/{callId}",
      ({ params, response }) => {
        const found = state.recordings[params.apiName]?.calls.find(
          ({ call }) => String(call.id) === String(params.callId),
        );
        return found ? response(200).json(found) : response.untyped(notFound());
      },
    ),

    http.get("/apis/{apiName}/traffic", ({ params, query, response }) => {
      const api = find(params.apiName);
      if (!api) {
        return response.untyped(notFound());
      }
      if (!api.deployed) {
        return response.untyped(notDeployed());
      }
      const period = query.get("period") ?? "24h";
      const ref = api.deployedSpec?.address?.gateway;
      if (!ref || !gatewayOf(state, ref)?.capabilities.trafficMetrics) {
        return response(200).json({ state: "unsupported", period });
      }
      return response(200).json(
        state.traffic === "ok"
          ? trafficOf(period)
          : { state: state.traffic, period },
      );
    }),
  ];
}
