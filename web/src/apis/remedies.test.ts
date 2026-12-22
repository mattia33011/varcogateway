// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import { remedies } from "./remedies";

describe("remedies", () => {
  it("tells what to do after probeFailed: remove the cause, then retry the deploy", () => {
    expect(remedies.probeFailed).toMatch(/policy of others/);
    expect(remedies.probeFailed).toMatch(/Retry deploy/);
  });

  it("tells what to do after certificateInvalid, and that no deploy is needed", () => {
    expect(remedies.certificateInvalid).toMatch(/Secret named above/);
    expect(remedies.certificateInvalid).toMatch(/nothing was taken away/);
    expect(remedies.certificateInvalid).toMatch(/no deploy/);
  });
});
