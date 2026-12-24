// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { HttpResponse } from "msw";
import type { createOpenApiHttp } from "openapi-msw";

import type { Schemas } from "@/api/client";
import type { paths } from "@/api/schema.gen";
import { checkName, forbidden, notFound, problem } from "@/mocks/problems";
import type { MockState } from "@/mocks/state";

type Http = ReturnType<typeof createOpenApiHttp<paths>>;
type Api = Schemas["Api"];
type Consumer = Schemas["Consumer"];
type Key = Schemas["Key"];
type Reason = Schemas["Reason"];

const noteMaxLength = 200;
const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";

function random(length: number, characters: string) {
  const bytes = crypto.getRandomValues(new Uint8Array(length));
  return Array.from(bytes, (byte) => characters[byte % characters.length]).join(
    "",
  );
}

const exposesKeys = (api: Api) =>
  api.deployed && api.deployedSpec?.protection === "protected";

/** What the cluster has to say about a new access of an API. */
function waitingReason(api: Api): Reason {
  if (!api.deployed) {
    return {
      code: "notDeployed",
      message: "It takes effect with the first deploy.",
    };
  }
  return api.deployedSpec?.protection === "public"
    ? {
        code: "apiPublic",
        message: "The deployed API is public: it answers without a key.",
      }
    : {
        code: "waitingForController",
        message: "The controller of Varco has not confirmed this Access yet.",
      };
}

/**
 * The operations on accesses and keys. Removals stay visible as `removing` and
 * `revoking` until `settleAfter` has passed, as in the cluster. The value of a
 * key is made for the answer that creates it and kept nowhere.
 */
export function accessHandlers(
  http: Http,
  {
    state,
    settleAfter,
    allowed,
    find,
    record,
  }: {
    state: MockState;
    settleAfter: number;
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
  const tasks: { due: number; run: () => void }[] = [];
  const later = (run: () => void) =>
    tasks.push({ due: Date.now() + settleAfter, run });

  /** Applies what the cluster has caught up with. */
  function settle() {
    for (const task of tasks.filter(({ due }) => Date.now() >= due)) {
      tasks.splice(tasks.indexOf(task), 1);
      task.run();
    }
  }

  const consumerOf = (name: string) =>
    state.consumers.find((item) => item.name === name);

  /**
   * Operators need the permission; the owner of a Consumer needs none, and
   * only after an Access was approved. Anyone else is told it is not theirs.
   */
  function keysRefused(action: Schemas["Action"], consumer?: Consumer) {
    if (allowed(action)) {
      return undefined;
    }
    if (!consumer) {
      return state.me.level === "developer" ? notFound() : forbidden();
    }
    if (consumer.owner !== state.me.user) {
      return state.me.level === "developer"
        ? problem(403, "notOwner", "This application is not yours.")
        : forbidden();
    }
    return action === "keys.create" && consumer.apis.length === 0
      ? forbidden()
      : undefined;
  }

  /** Brings the views of one Consumer in line with the accesses. */
  function sync(consumer: Consumer) {
    consumer.apis = state.apis.flatMap((api) =>
      api.access
        .filter(({ consumerName }) => consumerName === consumer.name)
        .map(({ status, reason }) => ({
          apiName: api.name,
          status,
          ...(reason && { reason }),
        })),
    );
    const accepting = state.apis.flatMap((api) =>
      exposesKeys(api)
        ? api.access.filter(
            (access) =>
              access.consumerName === consumer.name &&
              access.status !== "removing",
          )
        : [],
    );
    for (const key of consumer.keys) {
      if (key.status === "revoking" || key.status === "expired") {
        continue;
      }
      const failing = accepting.find(({ status }) => status === "error");
      delete key.reason;
      if (failing) {
        key.status = "error";
        if (failing.reason) {
          key.reason = failing.reason;
        }
      } else {
        key.status =
          accepting.length > 0 &&
          accepting.every(({ status }) => status === "active")
            ? "active"
            : "waiting";
      }
    }
    for (const api of state.apis) {
      for (const access of api.access) {
        if (access.consumerName === consumer.name) {
          // Its Keys, but for those of other environments.
          access.keys = consumer.keys.some(({ environment }) => environment)
            ? consumer.keys.filter(
                ({ environment }) =>
                  !environment || environment === api.environment,
              )
            : consumer.keys;
        }
      }
      api.accessCount = api.access.filter(
        ({ status }) => status !== "removing",
      ).length;
    }
  }

  /** A grant that is not applied yet, or one that is taken back. */
  function grant(api: Api, consumer: Consumer) {
    const existing = api.access.find(
      ({ consumerName }) => consumerName === consumer.name,
    );
    if (existing && existing.status !== "removing") {
      return;
    }
    const access: Schemas["Access"] = existing ?? {
      consumerName: consumer.name,
      status: "waiting",
      keys: consumer.keys,
    };
    access.status = "waiting";
    access.reason = waitingReason(api);
    if (!existing) {
      api.access.push(access);
    }
    sync(consumer);
    record("access.grant", "api", api.name);
    if (exposesKeys(api)) {
      later(() => {
        // Taken away meanwhile, or the API changed.
        if (access.status === "waiting" && exposesKeys(api)) {
          access.status = "active";
          delete access.reason;
          sync(consumer);
        }
      });
    }
  }

  function issue(
    consumer: Consumer,
    {
      note,
      expiresAt,
      environment,
    }: { note?: string; expiresAt?: string; environment?: string } = {},
    replaced?: string,
  ) {
    const value = `vk_${random(64, alphabet)}`;
    const key: Key = {
      id: `key-${random(16, alphabet).toLowerCase()}`,
      prefix: value.slice(0, 8),
      ...(note && { note }),
      createdAt: new Date().toISOString(),
      createdBy: state.me.user,
      ...(environment && { environment }),
      ...(expiresAt && { expiresAt }),
      status: "waiting",
    };
    consumer.keys.push(key);
    record(
      replaced ? "key.replace" : "key.create",
      "key",
      replaced ?? key.id,
      consumer.name,
    );
    return { key, value };
  }

  const badExpiry = (field: string, message: string) =>
    problem(422, "validationFailed", "The expiry is not valid.", {
      errors: [{ field, message }],
    });

  /** Whether a Key can be made for this environment. */
  function environmentFits(environment: string | undefined) {
    const known = state.me.environments;
    return known ? known.includes(environment ?? "") : !environment;
  }
  const badEnvironment = () =>
    problem(422, "validationFailed", "The environment is not valid.", {
      errors: [
        { field: "environment", message: "Must be one of the environments." },
      ],
    });

  /** Why a Key cannot be made with this end. */
  function expiryRefused(expiresAt: string | undefined) {
    const most = state.me.keyMaxLifetimeDays;
    if (!expiresAt) {
      return most
        ? badExpiry("expiresAt", `Required: a key lasts ${most} days at most.`)
        : undefined;
    }
    const end = Date.parse(expiresAt);
    if (most && end > Date.now() + most * 86_400_000 + 300_000) {
      return badExpiry("expiresAt", `A key lasts ${most} days at most.`);
    }
    return end <= Date.now()
      ? badExpiry("expiresAt", "Must be in the future.")
      : undefined;
  }

  /** The Key limit counts neither the Keys being revoked nor expired ones. */
  function limitRefused(consumer: Consumer) {
    const counted = consumer.keys.filter(
      ({ status }) => status !== "revoking" && status !== "expired",
    ).length;
    const limit = consumer.maxKeys ?? state.keyLimit;
    return consumer.owner && counted >= limit
      ? problem(
          409,
          "keyLimitReached",
          `This application has ${counted} of ${limit} Keys: revoke one first.`,
        )
      : undefined;
  }

  const created = (consumer: Consumer, made: ReturnType<typeof issue>) => {
    sync(consumer);
    return HttpResponse.json<Schemas["KeyCreated"]>(
      { consumerName: consumer.name, key: made.key, value: made.value },
      { status: 201, headers: { "Cache-Control": "no-store" } },
    );
  };

  const handlers = [
    http.put(
      "/apis/{apiName}/access/{consumerName}",
      ({ params, response }) => {
        if (!allowed("apis.manageAccess")) {
          return response.untyped(forbidden());
        }
        const api = find(params.apiName);
        const consumer = consumerOf(params.consumerName);
        if (!api || !consumer) {
          return response.untyped(notFound());
        }
        if (consumer.deleting) {
          return response.untyped(
            problem(409, "resourceDeleting", "The consumer is being deleted."),
          );
        }
        if (api.status === "deleting") {
          return response.untyped(
            problem(409, "resourceDeleting", "The API is being deleted."),
          );
        }
        grant(api, consumer);
        return response(202).empty();
      },
    ),

    http.delete(
      "/apis/{apiName}/access/{consumerName}",
      ({ params, response }) => {
        if (!allowed("apis.manageAccess")) {
          return response.untyped(forbidden());
        }
        const api = find(params.apiName);
        if (!api) {
          return response.untyped(notFound());
        }
        const access = api.access.find(
          ({ consumerName }) => consumerName === params.consumerName,
        );
        if (!access) {
          return response.untyped(
            problem(404, "notFound", "This consumer has no access to the API."),
          );
        }
        if (api.status === "deleting") {
          return response.untyped(
            problem(409, "resourceDeleting", "The API is being deleted."),
          );
        }
        if (access.status !== "removing") {
          access.status = "removing";
          delete access.reason;
          const consumer = consumerOf(access.consumerName);
          if (consumer) {
            sync(consumer);
          }
          record("access.remove", "api", api.name);
          later(() => {
            // Granted again meanwhile.
            if (access.status !== "removing") {
              return;
            }
            api.access.splice(api.access.indexOf(access), 1);
            if (consumer) {
              sync(consumer);
            }
          });
        }
        return response(202).empty();
      },
    ),

    http.post("/apis/{apiName}/keys", async ({ params, request, response }) => {
      if (!allowed("apis.addKey")) {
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
      const { name, expiresAt } = await request.json();
      const refused =
        checkName(name, state.consumers) ?? expiryRefused(expiresAt);
      if (refused) {
        return response.untyped(refused);
      }
      // What an access or a key refers to is not free: a new Consumer would
      // inherit it.
      if (
        state.apis.some(({ access }) =>
          access.some((a) => a.consumerName === name),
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
      const consumer: Consumer = {
        name,
        deleting: false,
        keys: [],
        apis: [],
      };
      state.consumers.push(consumer);
      record("consumer.create", "consumer", name);
      const made = issue(consumer, {
        ...(expiresAt && { expiresAt }),
        ...(api.environment && { environment: api.environment }),
      });
      grant(api, consumer);
      return response.untyped(created(consumer, made));
    }),

    http.delete("/consumers/{consumerName}", ({ params, response }) => {
      if (!allowed("consumers.delete")) {
        return response.untyped(forbidden());
      }
      const consumer = consumerOf(params.consumerName);
      if (!consumer) {
        return response.untyped(
          problem(404, "notFound", "There is no consumer with this name."),
        );
      }
      // Deleting one that is being deleted is not an error.
      if (!consumer.deleting) {
        // Its keys and accesses are taken out first, then the Consumer goes.
        consumer.deleting = true;
        for (const key of consumer.keys) {
          key.status = "revoking";
          delete key.reason;
        }
        for (const api of state.apis) {
          for (const access of api.access) {
            if (access.consumerName === consumer.name) {
              access.status = "removing";
              delete access.reason;
            }
          }
        }
        sync(consumer);
        record("consumer.delete", "consumer", consumer.name);
        later(() => {
          for (const api of state.apis) {
            api.access = api.access.filter(
              ({ consumerName }) => consumerName !== consumer.name,
            );
            api.accessCount = api.access.filter(
              ({ status }) => status !== "removing",
            ).length;
          }
          state.consumers.splice(state.consumers.indexOf(consumer), 1);
        });
      }
      return response(202).empty();
    }),

    http.post(
      "/consumers/{consumerName}/keys",
      async ({ params, request, response }) => {
        const consumer = consumerOf(params.consumerName);
        const refused = keysRefused("keys.create", consumer);
        if (refused) {
          return response.untyped(refused);
        }
        if (!consumer) {
          return response.untyped(notFound());
        }
        if (consumer.deleting) {
          return response.untyped(
            problem(409, "resourceDeleting", "The consumer is being deleted."),
          );
        }
        const full = limitRefused(consumer);
        if (full) {
          return response.untyped(full);
        }
        const { note, expiresAt, environment } = (await request
          .json()
          .catch(() => ({}))) as {
          note?: string;
          expiresAt?: string;
          environment?: string;
        };
        if (!environmentFits(environment)) {
          return response.untyped(badEnvironment());
        }
        const badEnd = expiryRefused(expiresAt);
        if (badEnd) {
          return response.untyped(badEnd);
        }
        if (note !== undefined && note.length > noteMaxLength) {
          const message = `Use at most ${noteMaxLength} characters.`;
          return response.untyped(
            problem(422, "validationFailed", "The note is not valid.", {
              errors: [{ field: "note", message }],
            }),
          );
        }
        return response.untyped(
          created(
            consumer,
            issue(consumer, {
              ...(note && { note }),
              ...(expiresAt && { expiresAt }),
              ...(environment && { environment }),
            }),
          ),
        );
      },
    ),

    http.patch(
      "/consumers/{consumerName}/keys/{keyId}",
      async ({ params, request, response }) => {
        const consumer = consumerOf(params.consumerName);
        const refused = keysRefused("keys.revoke", consumer);
        if (refused) {
          return response.untyped(refused);
        }
        const key = consumer?.keys.find(({ id }) => id === params.keyId);
        if (!key) {
          return response.untyped(notFound());
        }
        const { expiresAt } = await request.json();
        if (Date.parse(expiresAt) <= Date.now()) {
          return response.untyped(
            badExpiry("expiresAt", "Must be in the future."),
          );
        }
        if (key.expiresAt && expiresAt >= key.expiresAt) {
          return response.untyped(
            badExpiry(
              "expiresAt",
              "Must be earlier than the expiry the key has: it can only be brought forward.",
            ),
          );
        }
        key.expiresAt = expiresAt;
        record("key.changeExpiry", "key", key.id, params.consumerName);
        return response(200).json(key);
      },
    ),

    http.post(
      "/consumers/{consumerName}/keys/{keyId}/replace",
      async ({ params, request, response }) => {
        const consumer = consumerOf(params.consumerName);
        const refused = keysRefused("keys.create", consumer);
        if (refused) {
          return response.untyped(refused);
        }
        const old = consumer?.keys.find(({ id }) => id === params.keyId);
        if (!consumer || !old) {
          return response.untyped(notFound());
        }
        const { note, expiresAt, oldExpiresAt, environment } =
          await request.json();
        const badEnd = expiryRefused(expiresAt);
        if (badEnd) {
          return response.untyped(badEnd);
        }
        if (old.replacedBy) {
          return response.untyped(
            problem(
              409,
              "keyReplaced",
              "This key was replaced already: replace the newer one.",
            ),
          );
        }
        const full = limitRefused(consumer);
        if (full) {
          return response.untyped(full);
        }
        const { key, value } = issue(
          consumer,
          {
            ...(note && { note }),
            ...(expiresAt && { expiresAt }),
            ...((old.environment ?? environment) && {
              environment: old.environment ?? environment!,
            }),
          },
          old.id,
        );
        old.replacedBy = {
          id: key.id,
          prefix: key.prefix,
          createdAt: key.createdAt,
        };
        delete old.expiringSoon;
        if (oldExpiresAt && !(old.expiresAt && old.expiresAt < oldExpiresAt)) {
          old.expiresAt = oldExpiresAt;
        }
        sync(consumer);
        return HttpResponse.json<Schemas["KeyCreated"]>(
          {
            consumerName: consumer.name,
            key,
            value,
            ...(oldExpiresAt && { oldKeyEnd: "set" as const }),
          },
          { status: 201, headers: { "Cache-Control": "no-store" } },
        );
      },
    ),

    http.delete(
      "/consumers/{consumerName}/keys/{keyId}",
      ({ params, response }) => {
        const consumer = consumerOf(params.consumerName);
        const refused = keysRefused("keys.revoke", consumer);
        if (refused) {
          return response.untyped(refused);
        }
        const key = consumer?.keys.find(({ id }) => id === params.keyId);
        if (!consumer || !key) {
          return response.untyped(
            problem(404, "notFound", "There is no such key."),
          );
        }
        if (key.status !== "revoking") {
          key.status = "revoking";
          delete key.reason;
          record("key.revoke", "key", key.id);
          later(() => {
            consumer.keys.splice(consumer.keys.indexOf(key), 1);
            sync(consumer);
          });
        }
        return response(202).empty();
      },
    ),
  ];
  /** Brings every Consumer in line with the accesses, as after an API is gone. */
  const syncConsumers = () => state.consumers.forEach(sync);

  return { handlers, settle, syncConsumers };
}
