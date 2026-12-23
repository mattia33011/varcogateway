// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { GateKind } from "@/components/gate";

type Item = Schemas["CatalogApi"];

const having = (api: Item, state: Schemas["CatalogAccessState"]) =>
  api.applications
    .filter((item) => item.state === state)
    .map(({ application }) => application);

export const grantedTo = (api: Item) => having(api, "granted");

/** How an API of the catalog is drawn for the person, and the word for it. */
export function lookOf(api: Item): { gate: GateKind; word: string } {
  if (api.protection === "public") {
    return { gate: "public", word: "Public" };
  }
  if (having(api, "granted").length > 0) {
    return { gate: "ready", word: "Granted" };
  }
  if (having(api, "pending").length > 0) {
    return { gate: "waiting", word: "Pending" };
  }
  if (having(api, "rejected").length > 0) {
    return { gate: "error", word: "Rejected" };
  }
  return { gate: "draft", word: api.requestable ? "" : "Not available" };
}

/** What stands under the name in the list. */
export function briefOf(api: Item) {
  if (api.protection === "public") {
    return "No Key needed";
  }
  return api.applications.length > 0
    ? api.applications.map(({ application }) => application).join(", ")
    : api.url.replace(/^https?:\/\//, "");
}

export const canCall = (api: Item) =>
  ["public", "ready"].includes(lookOf(api).gate);

export const groupsOf = (apis: Item[]) =>
  [
    { title: "You can call", apis: apis.filter(canCall) },
    {
      title: "Waiting for an answer",
      apis: apis.filter((api) => lookOf(api).gate === "waiting"),
    },
    {
      title: "You can ask for",
      apis: apis.filter((api) => ["error", "draft"].includes(lookOf(api).gate)),
    },
  ].filter((group) => group.apis.length > 0);

/** The APIs with the search in the name, the address, an application or the word. */
export function selectApis(apis: Item[], search: string) {
  const wanted = search.trim().toLowerCase();
  return apis.filter((api) =>
    [
      api.name,
      api.url,
      lookOf(api).word,
      ...api.applications.map(({ application }) => application),
    ]
      .join("\n")
      .toLowerCase()
      .includes(wanted),
  );
}

/** What the person can do about an API, in a sentence. */
export function sentenceOf(api: Item) {
  switch (lookOf(api).gate) {
    case "public":
      return "This API is Public: it answers without a Key.";
    case "ready":
      return `Call it with a Key of ${grantedTo(api).join(" or ")}.`;
    case "waiting":
      return `You asked for access for ${having(api, "pending").join(" and ")}. An Operator answers.`;
    case "error":
    case "draft":
      return api.requestable
        ? "You need a Key to call this API. Ask for access, and an Operator answers."
        : "You need a Key to call this API, and it takes no requests now.";
  }
}

/** What the form is called, from what the person already asked. */
export function requestLabel(api: Item) {
  if (api.applications.some(({ state }) => state !== "rejected")) {
    return "Ask for another application";
  }
  return api.applications.length > 0 ? "Ask again" : "Ask for access";
}
