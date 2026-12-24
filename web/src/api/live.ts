// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";
import {
  useQueryClient,
  type QueryClient,
  type QueryKey,
} from "@tanstack/react-query";

import {
  apisQuery,
  catalogQuery,
  consumersQuery,
  myApplicationsQuery,
  myRequestsQuery,
  recordingsKey,
} from "@/api/queries";

const apis = apisQuery.queryKey;
const consumers = consumersQuery.queryKey;
const applications = myApplicationsQuery.queryKey;
// Every change of a person is in the history too.
const history = ["history"];

/** What shows each kind of thing that the server says has changed. */
const shownBy: Record<string, readonly QueryKey[]> = {
  apis: [apis, catalogQuery.queryKey, applications, history],
  consumers: [consumers, apis, applications, history],
  keys: [consumers, apis, applications, history],
  requests: [myRequestsQuery.queryKey, history],
  recordings: [recordingsKey],
};

/** The least time between two readings: the server may tell of many changes. */
export const readAtMostEvery = 1_000;
/** How soon a stream that the server refused is asked for again. */
export const askAgainAfter = 10_000;

/**
 * Reads again what is on screen as soon as the server says that it changed.
 * Changes are missed while the stream is closed, so everything is read when it
 * opens again. The regular reading goes on: this only makes it sooner.
 */
export function followChanges(client: QueryClient) {
  let stream: EventSource | undefined;
  let missed = false;
  let changed = new Set<string>();
  let reading: ReturnType<typeof setTimeout> | undefined;
  let asking: ReturnType<typeof setTimeout> | undefined;

  function read() {
    if (changed.size === 0) {
      reading = undefined;
      return;
    }
    const keys = new Set([...changed].flatMap((kind) => shownBy[kind] ?? []));
    changed = new Set();
    for (const queryKey of keys) {
      // Only what is on screen is read; the rest when it is shown.
      void client.invalidateQueries({ queryKey });
    }
    reading = setTimeout(read, readAtMostEvery);
  }

  function tell(kinds: Iterable<string>) {
    for (const kind of kinds) {
      changed.add(kind);
    }
    if (reading === undefined) {
      read();
    }
  }

  function close() {
    clearTimeout(asking);
    stream?.close();
    stream = undefined;
  }

  function open() {
    close();
    // A browser keeps few connections to one server: a tab that nobody looks at
    // does not hold one.
    if (document.visibilityState === "hidden") {
      missed = true;
      return;
    }
    const current = new EventSource("/api/v1/changes");
    stream = current;
    current.onopen = () => {
      if (missed) {
        missed = false;
        tell(Object.keys(shownBy));
      }
    };
    current.addEventListener("changed", ({ data }: MessageEvent<string>) => {
      const kinds: unknown = JSON.parse(data);
      if (Array.isArray(kinds)) {
        tell(kinds.map(String));
      }
    });
    current.onerror = () => {
      missed = true;
      // The browser asks again by itself, but not after a refusal.
      if (current.readyState === EventSource.CLOSED && stream === current) {
        clearTimeout(asking);
        asking = setTimeout(open, askAgainAfter);
      }
    };
  }

  document.addEventListener("visibilitychange", open);
  open();
  return () => {
    document.removeEventListener("visibilitychange", open);
    clearTimeout(reading);
    close();
  };
}

/** Follows the changes while the panel is open. */
export function useLiveChanges() {
  const client = useQueryClient();
  useEffect(() => followChanges(client), [client]);
}
