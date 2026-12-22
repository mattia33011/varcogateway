// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from "vitest";

import {
  forgetEdit,
  hasKeptEdits,
  keepEdit,
  keptEdit,
} from "@/apis/kept-edits";
import { toForm } from "@/apis/spec-form";

const base = toForm({ protection: "protected" });
const edit = {
  baseRevision: "3",
  base,
  values: { ...base, pathPrefix: "/mine" },
};
const user = "oidc:operator@example.com";

describe("edits kept in the tab", () => {
  it("are given back to who made them", () => {
    expect(hasKeptEdits()).toBe(false);
    keepEdit("orders", user, edit);
    expect(hasKeptEdits()).toBe(true);
    expect(keptEdit("orders", user)).toEqual(edit);
    expect(keptEdit("catalog", user)).toBeNull();
  });

  it("are not shown to another person", () => {
    keepEdit("orders", user, edit);
    expect(keptEdit("orders", "oidc:other@example.com")).toBeNull();
  });

  it("can be forgotten", () => {
    keepEdit("orders", user, edit);
    forgetEdit("orders");
    expect(keptEdit("orders", user)).toBeNull();
    expect(hasKeptEdits()).toBe(false);
  });

  it.each([
    "not json",
    "null",
    "{}",
    JSON.stringify({ user, baseRevision: "1", base: {}, values: {} }),
    JSON.stringify({ user, baseRevision: 1, base, values: base }),
  ])("ignores what it did not write: %s", (stored) => {
    window.sessionStorage.setItem("varco-unsaved:orders", stored);
    expect(keptEdit("orders", user)).toBeNull();
  });

  it("does without storage when the browser refuses it", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("refused");
    });
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("refused");
    });
    expect(() => keepEdit("orders", user, edit)).not.toThrow();
    expect(keptEdit("orders", user)).toBeNull();
  });
});
