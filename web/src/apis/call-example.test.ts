// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { callAddress, callExample } from "@/apis/call-example";
import { newDraft } from "@/mocks/state";

describe("callAddress", () => {
  it("uses the address to call of a deployed API", () => {
    expect(
      callAddress({ ...newDraft("a"), url: "https://api.example.com/a" }),
    ).toEqual({ address: "https://api.example.com/a", deployed: true });
  });

  it("falls back to the draft of one that is not deployed", () => {
    const api = newDraft("a");
    api.draft = {
      protection: "protected",
      address: {
        gateway: { namespace: "g", name: "n" },
        host: "api.example.com",
        pathPrefix: "/a",
      },
    };
    expect(callAddress(api)).toEqual({
      address: "https://api.example.com/a",
      deployed: false,
    });
    expect(callAddress(newDraft("b")).address).toBeUndefined();
  });
});

describe("callExample", () => {
  it("sends the key as a bearer token", () => {
    expect(callExample("https://api.example.com/a", "vk_X")).toBe(
      'curl "https://api.example.com/a" \\\n  -H "Authorization: Bearer vk_X"',
    );
  });

  it("does not invent an address", () => {
    expect(callExample(undefined, "vk_X")).toContain("<address of the API>");
  });
});
