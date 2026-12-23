// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { GateKind } from "@/components/gate";
import { countedKeys } from "@/consumers/counted-keys";
import { liveKeys, stateOf } from "@/consumers/state";

type Consumer = Schemas["Consumer"];

const plural = (count: number, one: string) =>
  `${count} ${count === 1 ? one : `${one}s`}`;

/**
 * How a Consumer is drawn and the words next to it: what is wrong or missing,
 * not only that something is. An old answer does not say what works.
 */
export function lookOf(
  consumer: Consumer,
  outdated: boolean,
): { gate: GateKind; word: string } {
  const { keys, apis } = consumer;
  switch (stateOf(consumer)) {
    case "deleting":
      return { gate: "waiting", word: "Deleting" };
    case "error": {
      const broken = keys.filter(({ status }) => status === "error").length;
      const [api] = apis.filter(({ status }) => status === "error");
      return {
        gate: "error",
        word: broken
          ? `${plural(broken, "Key")} in error`
          : `${api?.apiName} in error`,
      };
    }
    case "waiting":
      return {
        gate: "waiting",
        word: liveOrGoing(keys).some(({ status }) => status !== "active")
          ? "Key changing"
          : "Access changing",
      };
    case "active":
    case "unused":
      if (keys.length === 0) {
        return { gate: "draft", word: "No Key yet" };
      }
      if (liveKeys(consumer).length === 0) {
        return { gate: "draft", word: "Keys expired" };
      }
      if (apis.length === 0) {
        return { gate: "draft", word: "No API yet" };
      }
      return outdated
        ? { gate: "draft", word: "Unknown" }
        : { gate: "ready", word: "Active" };
  }
}

const liveOrGoing = (keys: Consumer["keys"]) =>
  keys.filter(({ status }) => status !== "expired");

/** How many Keys are close to their end and were not replaced. */
export const expiringKeys = (keys: { expiringSoon?: boolean }[]) =>
  keys.filter(({ expiringSoon }) => expiringSoon).length;

/** ", a Key expires soon": what stands after the line of the list. */
export function expiryRemark(keys: { expiringSoon?: boolean }[]) {
  const count = expiringKeys(keys);
  return count === 0
    ? ""
    : count === 1
      ? ", a Key expires soon"
      : `, ${count} Keys expire soon`;
}

/** Something is wrong or under way, and it is not only going away. */
export const needsYou = (consumer: Consumer) =>
  ["error", "waiting"].includes(stateOf(consumer));

/** The Consumers with the search in the name, the owner, an API or the word. */
export function selectConsumers(
  consumers: Consumer[],
  search: string,
  outdated: boolean,
) {
  const wanted = search.trim().toLowerCase();
  return consumers.filter((consumer) =>
    [
      consumer.name,
      consumer.owner ?? "",
      ...consumer.apis.map(({ apiName }) => apiName),
      lookOf(consumer, outdated).word,
    ]
      .join("\n")
      .toLowerCase()
      .includes(wanted),
  );
}

/** What stands under the name in the list. */
export const briefOf = ({ apis, keys }: Consumer) =>
  apis.length > 0
    ? apis.map(({ apiName }) => apiName).join(", ")
    : keys.length > 0
      ? plural(keys.length, "Key")
      : "No Key and no API";

/** "2 Keys, 1 working". */
export function keysOf({ keys }: Consumer) {
  const working = keys.filter(({ status }) => status === "active").length;
  return keys.length === 0
    ? "No Key yet"
    : working === keys.length
      ? plural(keys.length, "Key")
      : `${plural(keys.length, "Key")}, ${working} working`;
}

/** Only a Consumer with an owner has a limit, which may be the default one. */
export function limitReached(consumer: Consumer) {
  return (
    consumer.owner !== undefined &&
    consumer.maxKeys !== undefined &&
    countedKeys(consumer) >= consumer.maxKeys
  );
}

/** A Consumer in a sentence: what it can call, and whose it is. */
export function sentenceOf(consumer: Consumer) {
  const { owner, maxKeys, apis } = consumer;
  const access =
    apis.length === 0
      ? "Has access to no API yet."
      : `Has access to ${plural(apis.length, "API")}${
          liveKeys(consumer).length === 0 ? ", but no Key to call with" : ""
        }.`;
  // The default of the configuration is not in the contract for Operators.
  const whose = !owner
    ? "It has no owner, so no Key limit."
    : maxKeys === undefined
      ? `Owned by ${owner}, with the default Key limit.`
      : `Owned by ${owner}, who can have up to ${plural(maxKeys, "Key")}.`;
  return `${access} ${whose}`;
}
