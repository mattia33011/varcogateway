// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { focusManager } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type MockInstance,
} from "vitest";

import { App } from "@/app";
import { createHandlers } from "@/mocks/handlers";
import { createState, type MockScenario } from "@/mocks/state";
import { routes } from "@/routes";
import { browser } from "@/session/browser";
import { server } from "@/test/server";

let replace: MockInstance<typeof browser.replace>;
let requests: string[];

beforeEach(() => {
  replace = vi.spyOn(browser, "replace").mockImplementation(() => {});
  requests = [];
  server.events.removeAllListeners();
  server.events.on("request:start", ({ request }) => {
    requests.push(`${request.method} ${new URL(request.url).pathname}`);
  });
});

function mock(scenario: MockScenario) {
  const state = createState(scenario);
  server.use(...createHandlers(state));
  return state;
}

/** As when the window gets the focus again a while later. */
function readAgain() {
  const later = Date.now() + 10_000;
  vi.spyOn(Date, "now").mockReturnValue(later);
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
}

afterEach(() => focusManager.setFocused(undefined));

function open(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return { router, ...render(<App router={router} />) };
}

const heading = (name: string, timeout = 1000) =>
  screen.findByRole("heading", { level: 1, name }, { timeout });
const mainNav = () => screen.queryByRole("navigation", { name: "Main" });
const refuse = (path: string, status: number) =>
  http.get(path, () =>
    HttpResponse.json(
      { status, code: "internal", title: `Refused with ${status}` },
      { status, headers: { "Content-Type": "application/problem+json" } },
    ),
  );

describe("without a session", () => {
  it("goes to the login with the current address, and comes back", async () => {
    const state = mock("signed-out");
    const first = open("/consumers?q=web#keys");
    expect(await heading("Redirecting to sign in")).toBeInTheDocument();
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      "/auth/login?returnTo=%2Fconsumers%3Fq%3Dweb%23keys",
    );
    expect(mainNav()).not.toBeInTheDocument();
    expect(requests).toEqual(["GET /api/v1/me"]);

    // The backend signs the person in and sends the browser to returnTo.
    first.unmount();
    state.signedIn = true;
    const returnTo = new URL(
      replace.mock.calls[0]![0],
      window.location.origin,
    ).searchParams.get("returnTo")!;
    const second = open(returnTo);
    expect(await heading("Consumers")).toBeInTheDocument();
    expect(second.router.state.location.search).toBe("?q=web");
    expect(replace).toHaveBeenCalledTimes(1);
  });

  it("does not bounce when the login does not give a session", async () => {
    mock("signed-out");
    const first = open("/apis");
    await heading("Redirecting to sign in");
    first.unmount();

    open("/history");
    expect(await heading("Sign-in required")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/auth/login?returnTo=%2Fhistory",
    );
    expect(replace).toHaveBeenCalledTimes(1);
  });

  it("redirects once when a session ends while the panel is open", async () => {
    const state = mock("editor");
    open("/history");
    await screen.findByText("oidc:operator@example.com");

    state.signedIn = false;
    readAgain();
    expect(await heading("Redirecting to sign in")).toBeInTheDocument();
    readAgain();
    expect(mainNav()).not.toBeInTheDocument();
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      "/auth/login?returnTo=%2Fhistory",
    );
  });
});

describe("permissions that change while the panel is open", () => {
  it("leaves only the no-access screen", async () => {
    const state = mock("editor");
    open("/apis");
    await screen.findByText("oidc:operator@example.com");

    state.me = createState("no-access").me;
    readAgain();
    expect(await heading("No access")).toBeInTheDocument();
    expect(mainNav()).not.toBeInTheDocument();
  });

  it("keeps the panel when reading them again fails", async () => {
    mock("editor");
    open("/apis");
    await screen.findByText("oidc:operator@example.com");

    server.use(refuse("/api/v1/me", 501));
    const before = requests.filter((r) => r === "GET /api/v1/me").length;
    readAgain();
    await waitFor(() =>
      expect(requests.filter((r) => r === "GET /api/v1/me")).toHaveLength(
        before + 1,
      ),
    );
    await new Promise((done) => setTimeout(done, 50));
    expect(mainNav()).toBeInTheDocument();
  });
});

describe("without the minimum permissions", () => {
  it("shows only who the person is and how to sign out", async () => {
    mock("no-access");
    open("/consumers");
    expect(await heading("No access")).toBeInTheDocument();
    expect(screen.getByLabelText("Your identity")).toHaveTextContent(
      /^User oidc:guest@example.com Groups oidc:staff$/,
    );
    expect(
      screen.getAllByRole("button").map((button) => button.textContent),
    ).toEqual(["Copy", "Try again", "Sign out"]);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(mainNav()).not.toBeInTheDocument();
    expect(requests).toEqual(["GET /api/v1/me"]);
    expect(replace).not.toHaveBeenCalled();
  });

  it("lets the person in once the permissions are granted", async () => {
    const state = mock("no-access");
    open("/apis");
    await heading("No access");
    state.me = createState("editor").me;
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await heading("APIs")).toBeInTheDocument();
  });

  it("says so when there are no groups", async () => {
    const state = mock("no-access");
    state.me.groups = [];
    open("/");
    await heading("No access");
    expect(screen.getByLabelText("Your identity")).toHaveTextContent(
      /Groups none$/,
    );
  });

  it("signs out", async () => {
    const state = mock("no-access");
    open("/apis");
    await userEvent.click(
      await screen.findByRole("button", { name: "Sign out" }),
    );
    await waitFor(() =>
      expect(replace).toHaveBeenCalledExactlyOnceWith("/signed-out"),
    );
    expect(requests).toContain("POST /auth/logout");
    expect(state.signedIn).toBe(false);
  });
});

describe("signing out", () => {
  const signOut = async () =>
    userEvent.click(await screen.findByRole("button", { name: "Sign out" }));

  it("is offered in the sidebar", async () => {
    mock("editor");
    open("/apis");
    await signOut();
    await waitFor(() =>
      expect(replace).toHaveBeenCalledExactlyOnceWith("/signed-out"),
    );
  });

  it("counts a session that is already gone as done", async () => {
    mock("editor");
    server.use(
      http.post("/auth/logout", () => new HttpResponse(null, { status: 401 })),
    );
    open("/apis");
    await signOut();
    await waitFor(() =>
      expect(replace).toHaveBeenCalledExactlyOnceWith("/signed-out"),
    );
  });

  it.each([403, 501, 503])("reports a refusal with %i", async (status) => {
    mock("editor");
    server.use(
      http.post("/auth/logout", () => new HttpResponse(null, { status })),
    );
    open("/apis");
    await signOut();
    // The list may carry an alert of its own.
    const failed = await screen.findByText(/Sign out failed/);
    expect(failed.closest('[role="alert"]')).not.toBeNull();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeEnabled();
    expect(replace).not.toHaveBeenCalled();
  });

  it("does not turn into a login while it is under way", async () => {
    const state = mock("editor");
    server.use(
      http.post("/auth/logout", async () => {
        state.signedIn = false;
        readAgain();
        await delay(100);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    open("/apis");
    await signOut();
    await waitFor(() =>
      expect(replace).toHaveBeenCalledExactlyOnceWith("/signed-out"),
    );
    expect(requests.filter((r) => r === "GET /api/v1/me")).toHaveLength(2);
  });

  it("ends on a page that does not start a login by itself", async () => {
    mock("signed-out");
    open("/signed-out");
    expect(await heading("Signed out")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/auth/login?returnTo=%2F",
    );
    expect(requests).toEqual([]);
    expect(replace).not.toHaveBeenCalled();
  });
});

describe("permissions in the panel", () => {
  it("marks a read-only session", async () => {
    mock("read-only");
    open("/apis");
    await heading("APIs");
    expect(screen.getByText("Read-only access")).toBeInTheDocument();
  });

  it("does not mark a session that can act", async () => {
    mock("editor");
    open("/apis");
    await heading("APIs");
    expect(screen.queryByText("Read-only access")).not.toBeInTheDocument();
  });
});

describe("when who is signed in cannot be read", () => {
  it("shows that it is loading", () => {
    mock("editor");
    open("/apis");
    expect(screen.getByRole("status")).toHaveTextContent("Loading");
    expect(mainNav()).not.toBeInTheDocument();
  });

  it("reports an unimplemented backend once, and can try again", async () => {
    mock("editor");
    server.use(refuse("/api/v1/me", 501));
    open("/apis");
    expect(await heading("Varco is not available")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Refused with 501");
    expect(requests).toEqual(["GET /api/v1/me"]);
    expect(replace).not.toHaveBeenCalled();

    server.resetHandlers();
    mock("editor");
    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await heading("APIs")).toBeInTheDocument();
  });

  it("reports an unreachable backend after a few attempts", async () => {
    mock("unreachable");
    open("/apis");
    expect(await heading("Varco is not available", 6000)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The server cannot be reached.",
    );
    expect(requests).toHaveLength(3);
    expect(replace).not.toHaveBeenCalled();
  }, 10_000);

  it("reports an answer that is not from Varco", async () => {
    server.use(
      http.get("/api/v1/me", () => HttpResponse.html("<!doctype html>")),
    );
    open("/apis");
    expect(await heading("Varco is not available", 6000)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "The server gave an unexpected answer.",
    );
  }, 10_000);
});
