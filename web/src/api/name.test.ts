// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import contract from "../../../api/openapi.yaml?raw";
import { nameMaxLength, namePattern, nameSchema } from "@/api/name";

const refusal = (name: string) =>
  nameSchema.safeParse(name).error?.issues[0]?.message;

describe("resource name", () => {
  // The generated types carry no rules: this keeps the copy honest.
  it("follows the rules of the contract", () => {
    const schema = /\n {4}Name:\n(?: {6}.*\n)+/.exec(contract)?.[0];
    expect(schema).toContain(`pattern: "${namePattern.source}"`);
    expect(schema).toContain(`maxLength: ${nameMaxLength}\n`);
  });

  it.each(["a", "7", "orders", "orders-v2", "a--b", "a".repeat(63)])(
    "accepts %s",
    (name) => expect(nameSchema.parse(name)).toBe(name),
  );

  it("ignores spaces around it", () => {
    expect(nameSchema.parse("  orders ")).toBe("orders");
  });

  it.each(["", "   "])("asks for one instead of %j", (name) => {
    expect(refusal(name)).toBe("Enter a name.");
  });

  it("refuses one that is too long", () => {
    expect(refusal("a".repeat(64))).toBe("Use at most 63 characters.");
  });

  it.each(["Orders", "-orders", "orders-", "my orders", "a.b", "a_b", "città"])(
    "refuses %s",
    (name) => {
      expect(refusal(name)).toBe(
        "Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.",
      );
    },
  );
});
