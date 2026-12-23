// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { createOpenApiHttp } from "openapi-msw";

import type { Schemas } from "@/api/client";
import type { paths } from "@/api/schema.gen";
import { nameMaxLength, namePattern } from "@/api/name";
import { forbidden, notFound, problem } from "@/mocks/problems";
import type { MockState } from "@/mocks/state";

type Http = ReturnType<typeof createOpenApiHttp<paths>>;
type Api = Schemas["Api"];
type AccessRequest = Schemas["AccessRequest"];
type Consumer = Schemas["Consumer"];

const reasonMaxLength = 500;
const ownerPattern = /^oidc:\S+@\S+$/;
const states = ["pending", "approved", "rejected", "withdrawn"];

const invalid = (field: string, message: string) =>
  problem(422, "validationFailed", "The request is not valid.", {
    errors: [{ field, message }],
  });

/**
 * The operations of a Developer and of an approver on access requests. A
 * decision is accepted at once and applied after `settleAfter`, as the
 * controller does: until then the request stays `pending` and cannot be decided
 * again.
 */
export function requestHandlers(
  http: Http,
  {
    state,
    settleAfter,
    allowed,
    find,
    record,
    syncConsumers,
  }: {
    state: MockState;
    settleAfter: number;
    allowed: (action: Schemas["Action"]) => boolean;
    find: (name: string) => Api | undefined;
    record: (
      action: Schemas["HistoryEntry"]["action"],
      resourceType: Schemas["ResourceType"],
      resourceName: string,
    ) => void;
    syncConsumers: () => void;
  },
) {
  const tasks: { due: number; run: () => void }[] = [];
  /** Requests with a decision that is not applied yet. */
  const deciding = new Set<string>();

  function settle() {
    for (const task of tasks.filter(({ due }) => Date.now() >= due)) {
      tasks.splice(tasks.indexOf(task), 1);
      task.run();
    }
  }
  const later = (run: () => void) =>
    tasks.push({ due: Date.now() + settleAfter, run });

  const me = () => state.me.user;
  const isDeveloper = () => state.me.level === "developer";
  const consumerOf = (name: string) =>
    state.consumers.find((item) => item.name === name);
  const seen = (api: Api) =>
    api.deployed &&
    (!state.visibleApis || state.visibleApis.includes(api.name));
  const decidable = (apiName: string) =>
    !state.decidableApis || state.decidableApis.includes(apiName);

  /** What an application of the person stands at for one API. */
  function applicationsOf(api: Api): Schemas["CatalogApplication"][] {
    const mine = state.requests.filter(
      (item) =>
        item.requester === me() &&
        item.apiName === api.name &&
        item.state !== "withdrawn" &&
        !item.applicationRemoved,
    );
    const names = [...new Set(mine.map((item) => item.application))];
    return names.flatMap((application) => {
      // Newest first: the latest ask decides, a rejection only if nothing
      // else came after it.
      const latest = mine.find((item) => item.application === application);
      if (!latest || latest.state === "withdrawn") {
        return [];
      }
      return [
        {
          application,
          state:
            latest.state === "approved" ? ("granted" as const) : latest.state,
          requestId: latest.id,
          ...(latest.decisionReason && {
            decisionReason: latest.decisionReason,
          }),
          ...(latest.decidedAt && { decidedAt: latest.decidedAt }),
        },
      ];
    });
  }

  function catalogApi(api: Api): Schemas["CatalogApi"] {
    const shown = api.deployedSpec ?? api.draft;
    const retiring = api.status === "deleting";
    const open = shown.protection === "protected" && !retiring;
    return {
      name: api.name,
      url: api.url ?? "",
      protection: shown.protection,
      ...(shown.rateLimit && { rateLimit: shown.rateLimit }),
      requestable: open,
      ...(!open && {
        notRequestable: retiring
          ? {
              code: "apiRetiring" as const,
              message: "This API is being retired and takes no new requests.",
            }
          : {
              code: "apiPublic" as const,
              message: "Public: no Key needed.",
            },
      }),
      applications: applicationsOf(api),
    };
  }

  function previousOutcome(
    requester: string,
    apiName: string,
    application: string,
  ): AccessRequest["previousOutcome"] {
    const last = state.requests.find(
      (item) =>
        item.requester === requester &&
        item.apiName === apiName &&
        item.application === application &&
        item.state !== "pending" &&
        item.decidedAt,
    );
    return last
      ? {
          state: last.state,
          ...(last.decisionReason && { decisionReason: last.decisionReason }),
          decidedAt: last.decidedAt!,
        }
      : undefined;
  }

  /** The name is held by another owner, an Operator or a pending request. */
  const nameInUse = (application: string, requester: string) => {
    const holder = consumerOf(application);
    return (
      (holder !== undefined && holder.owner !== requester) ||
      state.requests.some(
        (item) =>
          item.application === application &&
          item.state === "pending" &&
          item.requester !== requester,
      )
    );
  };

  const taken = () =>
    problem(409, "nameInUse", "The application name is already in use.");

  const decided = () =>
    problem(409, "alreadyDecided", "This request has already been decided.");

  /** Counts the Keys that the limit counts. */
  const counted = (consumer: Consumer) =>
    consumer.keys.filter(
      ({ status }) => status !== "revoking" && status !== "expired",
    ).length;

  function decide(
    request: AccessRequest,
    outcome: "approved" | "rejected" | "withdrawn",
    reason?: string,
  ) {
    deciding.add(request.id);
    const by = me();
    later(() => {
      deciding.delete(request.id);
      request.state = outcome;
      request.decidedAt = new Date().toISOString();
      request.decidedBy = by;
      if (reason) {
        request.decisionReason = reason;
      }
      if (outcome !== "approved") {
        return;
      }
      // The controller creates the Consumer, or reuses it, and adds the Access.
      let consumer = consumerOf(request.application);
      if (!consumer) {
        consumer = {
          name: request.application,
          deleting: false,
          keys: [],
          apis: [],
          owner: request.requester,
        };
        state.consumers.push(consumer);
      }
      const api = find(request.apiName);
      if (api && !api.access.some((a) => a.consumerName === consumer.name)) {
        api.access.push({
          consumerName: consumer.name,
          status: "active",
          keys: consumer.keys,
        });
      }
      syncConsumers();
    });
  }

  const handlers = [
    http.get("/catalog", ({ response }) => {
      settle();
      return response(200).json({
        items: state.apis.filter(seen).map(catalogApi),
      });
    }),
    http.get("/catalog/{apiName}", ({ params, response }) => {
      settle();
      const api = find(params.apiName);
      return api && seen(api)
        ? response(200).json(catalogApi(api))
        : response.untyped(notFound());
    }),

    http.get("/requests", ({ query, response }) => {
      settle();
      const wanted = query.get("state");
      if (wanted && !states.includes(wanted)) {
        return response.untyped(invalid("state", "Unknown state."));
      }
      const inState = state.requests.filter(
        (item) => !wanted || item.state === wanted,
      );
      if (isDeveloper()) {
        return response(200).json({
          items: inState.filter((item) => item.requester === me()),
          undecidable: 0,
        });
      }
      return response(200).json({
        items: inState.filter((item) => decidable(item.apiName)),
        undecidable: inState.filter((item) => !decidable(item.apiName)).length,
      });
    }),

    http.post("/requests", async ({ request, response }) => {
      if (!isDeveloper()) {
        return response.untyped(forbidden());
      }
      const { apiName, application, reason } = await request.json();
      if (
        application.length > nameMaxLength ||
        !namePattern.test(application)
      ) {
        return response.untyped(
          invalid("application", "The name is not valid."),
        );
      }
      if (reason !== undefined && reason.length > reasonMaxLength) {
        return response.untyped(
          invalid("reason", `Use at most ${reasonMaxLength} characters.`),
        );
      }
      const api = find(apiName);
      if (!api || !seen(api)) {
        return response.untyped(notFound());
      }
      if (!catalogApi(api).requestable) {
        return response.untyped(
          problem(
            409,
            "apiNotRequestable",
            "This API takes no request for a Key.",
          ),
        );
      }
      if (
        state.requests.some(
          (item) =>
            item.requester === me() &&
            item.apiName === apiName &&
            item.application === application &&
            (item.state === "pending" || item.state === "approved"),
        )
      ) {
        return response.untyped(
          problem(
            409,
            "duplicateRequest",
            "You already asked for this API with this application.",
          ),
        );
      }
      if (nameInUse(application, me())) {
        return response.untyped(taken());
      }
      const pending = state.requests.filter(
        (item) => item.requester === me() && item.state === "pending",
      ).length;
      if (pending >= state.maxPending) {
        return response.untyped(
          problem(
            409,
            "requestLimitReached",
            `You have ${pending} requests pending: wait for a decision or withdraw one.`,
          ),
        );
      }
      const previous = previousOutcome(me(), apiName, application);
      const made: AccessRequest = {
        id: `req-${crypto.randomUUID().slice(0, 8)}`,
        apiName,
        application,
        ...(reason && { reason }),
        requester: me(),
        state: "pending",
        createdAt: new Date().toISOString(),
        ...(previous && { previousOutcome: previous }),
      };
      state.requests.unshift(made);
      record("request.create", "request", made.id);
      return response(201).json(made);
    }),

    http.post("/requests/{requestId}/withdraw", ({ params, response }) => {
      const found = state.requests.find((item) => item.id === params.requestId);
      if (!found) {
        return response.untyped(notFound());
      }
      if (found.requester !== me()) {
        return response.untyped(
          problem(403, "notOwner", "This request is not yours."),
        );
      }
      if (found.state !== "pending" || deciding.has(found.id)) {
        return response.untyped(decided());
      }
      decide(found, "withdrawn");
      record("request.withdraw", "request", found.id);
      return response(202).json(found);
    }),

    ...(["approve", "reject"] as const).map((verb) =>
      http.post(
        verb === "approve"
          ? "/requests/{requestId}/approve"
          : "/requests/{requestId}/reject",
        async ({ params, request, response }) => {
          if (!allowed("requests.decide")) {
            return response.untyped(forbidden());
          }
          const found = state.requests.find(
            (item) => item.id === params.requestId,
          );
          if (!found) {
            return response.untyped(notFound());
          }
          // Not one of the APIs the person can update.
          if (!decidable(found.apiName)) {
            return response.untyped(forbidden());
          }
          const { reason } = (await request.json().catch(() => ({}))) as {
            reason?: string;
          };
          if (reason !== undefined && reason.length > reasonMaxLength) {
            return response.untyped(
              invalid("reason", `Use at most ${reasonMaxLength} characters.`),
            );
          }
          if (found.state !== "pending" || deciding.has(found.id)) {
            return response.untyped(decided());
          }
          if (
            verb === "approve" &&
            nameInUse(found.application, found.requester)
          ) {
            return response.untyped(taken());
          }
          decide(found, verb === "approve" ? "approved" : "rejected", reason);
          record(`request.${verb}`, "request", found.id);
          return response(202).json(found);
        },
      ),
    ),

    http.get("/me/applications", ({ response }) => {
      settle();
      return response(200).json({
        items: state.consumers
          .filter((item) => item.owner === me() && !item.deleting)
          .map((item) => ({
            name: item.name,
            accesses: item.apis.map(({ apiName, status }) => ({
              apiName,
              status,
            })),
            keys: item.keys.map(
              ({
                id,
                prefix,
                note,
                createdAt,
                status,
                expiresAt,
                expiringSoon,
                replacedBy,
              }): Schemas["DeveloperKey"] => ({
                id,
                prefix,
                ...(note && { note }),
                createdAt,
                status,
                ...(expiresAt && { expiresAt }),
                ...(expiringSoon && { expiringSoon }),
                ...(replacedBy && { replacedBy }),
              }),
            ),
            keyCount: counted(item),
            keyLimit: item.maxKeys ?? state.keyLimit,
          })),
      });
    }),

    http.patch(
      "/consumers/{consumerName}",
      async ({ params, request, response }) => {
        if (!allowed("consumers.update")) {
          return response.untyped(forbidden());
        }
        const consumer = consumerOf(params.consumerName);
        if (!consumer) {
          return response.untyped(notFound());
        }
        const { owner, maxKeys } = await request.json();
        if (
          typeof owner === "string" &&
          (owner.length > 1024 || !ownerPattern.test(owner))
        ) {
          return response.untyped(
            invalid(
              "owner",
              "Use the identity, such as oidc:name@example.com.",
            ),
          );
        }
        if (
          typeof maxKeys === "number" &&
          (!Number.isInteger(maxKeys) || maxKeys < 1)
        ) {
          return response.untyped(
            invalid("maxKeys", "The Key limit is a whole number, at least 1."),
          );
        }
        if (owner === null) {
          delete consumer.owner;
        } else if (owner !== undefined) {
          consumer.owner = owner;
        }
        if (maxKeys === null) {
          delete consumer.maxKeys;
        } else if (maxKeys !== undefined) {
          consumer.maxKeys = maxKeys;
        }
        record("consumer.update", "consumer", consumer.name);
        return response(200).json(consumer);
      },
    ),
  ];

  return { handlers, settle };
}
