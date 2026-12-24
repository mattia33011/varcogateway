// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { QueryClient } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { createMemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { askAgainAfter, followChanges, readAtMostEvery } from "@/api/live";
import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState } from "@/mocks/state";
import { routes } from "@/routes";
import { server } from "@/test/server";

/** The stream of the server, as the browser sees it. */
class FakeStream extends EventTarget {
  static readonly CLOSED = 2;
  static all: FakeStream[] = [];
  static get last() {
    return FakeStream.all.at(-1)!;
  }
  readyState = 0;
  onopen?: () => void;
  onerror?: () => void;
  constructor(readonly url: string) {
    super();
    FakeStream.all.push(this);
  }
  opens() {
    this.readyState = 1;
    this.onopen?.();
  }
  tells(...kinds: string[]) {
    this.dispatchEvent(
      new MessageEvent("changed", { data: JSON.stringify(kinds) }),
    );
  }
  fails(readyState: number) {
    this.readyState = readyState;
    this.onerror?.();
  }
  close() {
    this.readyState = FakeStream.CLOSED;
  }
}

function look(state: DocumentVisibilityState) {
  vi.spyOn(document, "visibilityState", "get").mockReturnValue(state);
  document.dispatchEvent(new Event("visibilitychange"));
}

beforeEach(() => {
  FakeStream.all = [];
  vi.stubGlobal("EventSource", FakeStream);
});

describe("what is read again", () => {
  let stop: () => void;
  let read: string[];

  beforeEach(() => {
    vi.useFakeTimers();
    read = [];
    const client = new QueryClient();
    vi.spyOn(client, "invalidateQueries").mockImplementation((filters) => {
      read.push(String(filters?.queryKey?.[0]));
      return Promise.resolve();
    });
    stop = followChanges(client);
    FakeStream.last.opens();
  });
  afterEach(() => {
    stop();
    vi.useRealTimers();
  });

  it("reads what changed at once, each thing once", () => {
    expect(FakeStream.last.url).toBe("/api/v1/changes");
    expect(read).toEqual([]);
    FakeStream.last.tells("apis", "keys");
    expect(read).toContain("apis");
    expect(read).toContain("consumers");
    expect(read).not.toContain("requests");
    expect(new Set(read).size).toBe(read.length);
  });

  it("does not read at every one of many changes, and misses none", () => {
    FakeStream.last.tells("requests");
    const once = read.length;
    for (let i = 0; i < 20; i++) {
      FakeStream.last.tells("requests");
    }
    expect(read).toHaveLength(once);
    vi.advanceTimersByTime(readAtMostEvery);
    expect(read).toHaveLength(2 * once);
    vi.advanceTimersByTime(10 * readAtMostEvery);
    expect(read).toHaveLength(2 * once);
  });

  it("ignores a kind it does not know", () => {
    FakeStream.last.tells("gateways-of-tomorrow");
    expect(read).toEqual([]);
  });

  it("reads everything when the stream is back", () => {
    FakeStream.last.fails(0);
    expect(read).toEqual([]);
    FakeStream.last.opens();
    expect(read).toEqual(
      expect.arrayContaining(["apis", "consumers", "requests", "history"]),
    );
  });

  it("asks again, later, for a stream that was refused", () => {
    FakeStream.last.fails(FakeStream.CLOSED);
    vi.advanceTimersByTime(askAgainAfter - 1);
    expect(FakeStream.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeStream.all).toHaveLength(2);
  });

  it("holds no connection while nobody looks, then catches up", () => {
    const before = FakeStream.last;
    look("hidden");
    expect(before.readyState).toBe(FakeStream.CLOSED);
    expect(FakeStream.all).toHaveLength(1);
    look("visible");
    expect(FakeStream.all).toHaveLength(2);
    expect(read).toEqual([]);
    FakeStream.last.opens();
    expect(read).toContain("apis");
  });

  it("stops with the panel", () => {
    stop();
    expect(FakeStream.last.readyState).toBe(FakeStream.CLOSED);
    look("visible");
    expect(FakeStream.all).toHaveLength(1);
  });
});

describe("an open page", () => {
  function open() {
    const state = createState("editor");
    server.use(...createHandlers(state, { settleAfter: 60_000 }));
    const router = createMemoryRouter(routes, {
      initialEntries: ["/apis/orders"],
    });
    render(<App router={router} />);
    return { state, router };
  }

  it("shows a change made by others without waiting for its round", async () => {
    const { state } = open();
    await screen.findByRole("heading", { level: 1, name: "orders" });
    const orders = state.apis.find(({ name }) => name === "orders")!;
    orders.pendingChanges = true;
    act(() => FakeStream.last.tells("apis"));
    expect(
      await screen.findByRole("button", { name: /^Deploy/ }),
    ).toBeInTheDocument();
  });

  it("leaves an API as soon as somebody deletes it", async () => {
    const { state, router } = open();
    await screen.findByRole("heading", { level: 1, name: "orders" });
    state.apis = state.apis.filter(({ name }) => name !== "orders");
    act(() => FakeStream.last.tells("apis"));
    await vi.waitFor(() =>
      expect(router.state.location.pathname).toBe("/apis"),
    );
    expect(await screen.findByText(/was deleted/)).toBeInTheDocument();
  });
});
