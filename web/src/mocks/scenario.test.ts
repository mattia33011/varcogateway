// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from "vitest";

import { takeScenario } from "@/mocks/scenario";

const visit = (path: string) => window.history.replaceState(null, "", path);

describe("mock scenario", () => {
  afterEach(() => visit("/"));

  it("is the editor unless asked", () => {
    expect(takeScenario()).toBe("editor");
  });

  it("is taken from the address, then remembered", () => {
    visit("/apis?q=a&mock=read-only#x");
    expect(takeScenario()).toBe("read-only");
    expect(window.location.href).toBe("http://localhost:5173/apis?q=a#x");
    expect(takeScenario()).toBe("read-only");
  });

  it("ignores what it does not know", () => {
    visit("/apis?mock=root");
    expect(takeScenario()).toBe("editor");
  });
});
