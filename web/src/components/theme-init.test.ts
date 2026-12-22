// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

/// <reference types="node" />
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runInThisContext } from "node:vm";

import { afterEach, describe, expect, it, vi } from "vitest";

// The script that runs before the panel (public/theme-init.js), read as the
// browser gets it.
const script = readFileSync(
  resolve(
    dirname(fileURLToPath(import.meta.url)),
    "../../public/theme-init.js",
  ),
  "utf8",
);

function run(stored: string | null, systemDark: boolean) {
  window.localStorage.clear();
  if (stored) window.localStorage.setItem("varco-theme", stored);
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: systemDark && query.includes("dark"),
  }));
  runInThisContext(script);
  return [
    document.documentElement.dataset.theme,
    document.documentElement.style.colorScheme,
  ];
}

describe("theme-init.js", () => {
  afterEach(() => {
    document.documentElement.removeAttribute("data-theme");
    document.documentElement.style.colorScheme = "";
  });

  it.each([
    ["dark", false, "menta", "dark"],
    ["light", true, "menta-light", "light"],
    ["system", true, "menta", "dark"],
    ["system", false, "menta-light", "light"],
    [null, true, "menta", "dark"],
    [null, false, "menta-light", "light"],
    ["nonsense", false, "menta-light", "light"],
  ])("stored %s, system dark %s: %s", (stored, dark, theme, scheme) => {
    expect(run(stored, dark)).toEqual([theme, scheme]);
  });

  it("falls back to the system when the storage is refused", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("refused");
    });
    expect(run(null, true)).toEqual(["menta", "dark"]);
  });
});
