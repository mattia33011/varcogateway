// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import type { Schemas } from "@/api/client";
import type { GateKind } from "@/components/gate";

type Application = Schemas["Application"];
type Request = Schemas["AccessRequest"];

export const meterOf = ({ keyCount, keyLimit }: Application) =>
  `${keyCount} of ${keyLimit} Keys`;

/** How an application is drawn, and the words next to it. */
export function lookOf(application: Application): {
  gate: GateKind;
  word: string;
} {
  const { accesses, keys } = application;
  if (accesses.length === 0) {
    return { gate: "draft", word: "No API yet" };
  }
  if (keys.length === 0) {
    return { gate: "draft", word: "No Key yet" };
  }
  // Expired is final: it says nothing about the Keys that work.
  const live = keys.filter(({ status }) => status !== "expired");
  if (live.length === 0) {
    return { gate: "draft", word: "Keys expired" };
  }
  const states = [...accesses, ...live].map(({ status }) => status);
  if (states.includes("error")) {
    return { gate: "error", word: "Error" };
  }
  return states.every((status) => status === "active")
    ? { gate: "ready", word: "Active" }
    : { gate: "waiting", word: "Waiting" };
}

/** Something is left to do, or wrong. */
export const needsYou = (application: Application) =>
  lookOf(application).gate === "error" ||
  (application.accesses.length > 0 &&
    application.keys.every(({ status }) => status === "expired")) ||
  application.keys.some(({ expiringSoon }) => expiringSoon);

/** What an application can call, and what it waits for, in a sentence. */
export function sentenceOf(application: Application, requests: Request[]) {
  const { accesses, keys } = application;
  if (accesses.length === 0) {
    return requests.some(({ state }) => state === "pending")
      ? "It has access to no API yet. A request is waiting for an answer."
      : "It has access to no API yet. Ask for one in APIs.";
  }
  const names = accesses.map(({ apiName }) => apiName).join(", ");
  return keys.length === 0
    ? `It has access to ${names}. One step left: create your Key.`
    : `It has access to ${names}. Up to ${application.keyLimit} Keys.`;
}

/** Those with the search in the application, an API or the word. */
export const selectApplications = (items: Application[], search: string) =>
  items.filter((item) =>
    [
      item.name,
      lookOf(item).word,
      ...item.accesses.map(({ apiName }) => apiName),
    ]
      .join("\n")
      .toLowerCase()
      .includes(search.trim().toLowerCase()),
  );

export const selectRequests = (items: Request[], search: string) =>
  items.filter((item) =>
    [item.application, item.apiName, item.state]
      .join("\n")
      .toLowerCase()
      .includes(search.trim().toLowerCase()),
  );
