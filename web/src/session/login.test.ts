// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from "vitest";

import { browser } from "@/session/browser";
import { loginUrl, safeReturnTo, startLogin } from "@/session/login";

describe("return address", () => {
  it.each([
    "/",
    "/apis",
    "/apis/orders?tab=access#keys",
    "/history?resourceName=a%2Fb",
    "/authors",
    "/apiserver",
  ])("keeps %s", (path) => {
    expect(safeReturnTo(path)).toBe(path);
  });

  it.each([
    "",
    "apis",
    "https://evil.example.com/",
    "//evil.example.com/",
    "/\\evil.example.com",
    "/\t/evil.example.com",
    "/apis\n",
    "javascript:alert(1)",
    "/auth/login?returnTo=%2Fapis",
    "/auth",
    "/api/v1/me",
    "/signed-out",
    "/signed-out?x=1",
    "/apis/../auth/login",
    "/.//evil.example.com/",
  ])("replaces %j with the start page", (path) => {
    expect(safeReturnTo(path)).toBe("/");
  });

  it("is passed to the login route, encoded", () => {
    expect(loginUrl("/apis?q=a&b=1#x")).toBe(
      "/auth/login?returnTo=%2Fapis%3Fq%3Da%26b%3D1%23x",
    );
    expect(loginUrl("//evil.example.com")).toBe("/auth/login?returnTo=%2F");
  });
});

describe("automatic login", () => {
  const spy = () => vi.spyOn(browser, "replace").mockImplementation(() => {});

  it("navigates to the login route", () => {
    const replace = spy();
    expect(startLogin("/consumers")).toBe("redirecting");
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      "/auth/login?returnTo=%2Fconsumers",
    );
  });

  it("does not navigate again right after", () => {
    const replace = spy();
    const now = vi.spyOn(Date, "now").mockReturnValue(1_000_000);
    startLogin("/");
    now.mockReturnValue(1_059_000);
    expect(startLogin("/")).toBe("required");
    expect(replace).toHaveBeenCalledTimes(1);

    now.mockReturnValue(1_061_000);
    expect(startLogin("/")).toBe("redirecting");
    expect(replace).toHaveBeenCalledTimes(2);
  });

  it("leaves it to the person when it cannot remember attempts", () => {
    const replace = spy();
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("refused");
    });
    expect(startLogin("/")).toBe("required");
    expect(replace).not.toHaveBeenCalled();
  });
});
